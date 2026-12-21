package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/pquerna/otp/totp"
	"github.com/redis/go-redis/v9"

	"reet/backend/internal/errs"
	"reet/backend/internal/lib/job"
	"reet/backend/internal/lib/ratelimit"
	"reet/backend/internal/lib/secretbox"
	"reet/backend/internal/lib/token"
	"reet/backend/internal/model"
	"reet/backend/internal/repository"
	"reet/backend/internal/server"
)

const (
	otpTTL          = 5 * time.Minute
	otpMaxAttempts  = 5
	otpResendGap    = 30 * time.Second
	otpMaxPerHour   = 5
	totpMaxAttempts = 5

	AccessTTL          = 15 * time.Minute
	customerRefreshTTL = 30 * 24 * time.Hour
	staffRefreshTTL    = 12 * time.Hour
	challengeTTL       = 5 * time.Minute

	// ConsentVersion changes whenever the privacy notice changes (DPDP).
	ConsentVersion = "2026-12-v1"
)

type AuthService struct {
	server   *server.Server
	users    *repository.UserRepository
	sessions *repository.SessionRepository
	reviews  *repository.ReviewRepository
	box      *secretbox.Box

	// DeliverOTP sends the code to the phone. Defaults to an SMS job; tests swap it to capture the code.
	DeliverOTP func(ctx context.Context, phone, code string) error
}

func NewAuthService(s *server.Server, repos *repository.Repositories) (*AuthService, error) {
	box, err := secretbox.New(s.Config.Auth.EncryptionKey)
	if err != nil {
		return nil, err
	}
	a := &AuthService{server: s, users: repos.Users, sessions: repos.Sessions, reviews: repos.Reviews, box: box}
	a.DeliverOTP = a.smsOTP
	return a, nil
}

// LoginResult is what OTP/TOTP verification and refresh return. Exactly one of
// AccessToken or ChallengeToken is set.
type LoginResult struct {
	AccessToken       string      `json:"accessToken,omitempty"`
	ExpiresIn         int         `json:"expiresIn,omitempty"`
	User              *model.User `json:"user,omitempty"`
	TOTPRequired      bool        `json:"totpRequired,omitempty"`
	ChallengeToken    string      `json:"challengeToken,omitempty"`
	TOTPSetupRequired bool        `json:"totpSetupRequired,omitempty"`

	RefreshToken     string    `json:"-"`
	RefreshExpiresAt time.Time `json:"-"`
}

type ClientInfo struct {
	UserAgent string
	IP        string
}

func otpKeys(phone string) (code, attempts, cooldown, hourly string) {
	return "otp:code:" + phone, "otp:att:" + phone, "otp:cd:" + phone, "otp:hr:" + phone
}

func (a *AuthService) otpHash(phone, code string) []byte {
	m := hmac.New(sha256.New, []byte(a.server.Config.Auth.SecretKey))
	m.Write([]byte(phone + "|" + code))
	return m.Sum(nil)
}

func (a *AuthService) smsOTP(ctx context.Context, phone, code string) error {
	if a.server.Config.Primary.Env == "local" && a.server.Config.SMS.MSG91AuthKey == "" {
		a.server.Logger.Info().Str("phone", phone).Str("otp", code).Msg("OTP (local only, not sent)")
		return nil
	}
	if a.server.Job == nil {
		return errors.New("job service not configured")
	}
	task, err := job.NewSMSTask(job.SMSPayload{
		Phone:      phone,
		TemplateID: a.server.Config.SMS.OTPTemplateID,
		Vars:       map[string]string{"otp": code},
	}, true)
	if err != nil {
		return err
	}
	_, err = a.server.Job.Client.EnqueueContext(ctx, task)
	return err
}

// SendOTP issues a fresh 6-digit code: one per 30 s and five per hour per phone.
func (a *AuthService) SendOTP(ctx context.Context, phone string) error {
	rdb := a.server.Redis
	codeKey, attKey, cdKey, hrKey := otpKeys(phone)

	fresh, err := rdb.SetNX(ctx, cdKey, 1, otpResendGap).Result()
	if err != nil {
		return fmt.Errorf("otp cooldown: %w", err)
	}
	if !fresh {
		return errs.NewTooManyRequestsError("Please wait 30 seconds before requesting another OTP")
	}
	ok, err := ratelimit.Allow(ctx, rdb, hrKey, otpMaxPerHour, time.Hour)
	if err != nil {
		return fmt.Errorf("otp hourly limit: %w", err)
	}
	if !ok {
		return errs.NewTooManyRequestsError("Too many OTP requests. Try again in an hour")
	}

	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return err
	}
	code := fmt.Sprintf("%06d", n.Int64())

	if _, err := rdb.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.Set(ctx, codeKey, a.otpHash(phone, code), otpTTL)
		p.Del(ctx, attKey)
		return nil
	}); err != nil {
		return fmt.Errorf("store otp: %w", err)
	}
	return a.DeliverOTP(ctx, phone, code)
}

type VerifyOTPInput struct {
	Phone            string
	Code             string
	Consent          bool
	MarketingConsent bool
	Client           ClientInfo
}

// checkOTP checks a code sent to phone, burning it after too many wrong tries. A correct code
// stays valid until the caller deletes its keys, so a request can be retried (e.g. with consent).
func (a *AuthService) checkOTP(ctx context.Context, phone, code string) error {
	rdb := a.server.Redis
	codeKey, attKey, _, _ := otpKeys(phone)

	stored, err := rdb.Get(ctx, codeKey).Bytes()
	if errors.Is(err, redis.Nil) {
		return errs.BadRequest("OTP_EXPIRED", "OTP expired. Request a new one")
	}
	if err != nil {
		return fmt.Errorf("read otp: %w", err)
	}

	attempts, err := rdb.Incr(ctx, attKey).Result()
	if err != nil {
		return fmt.Errorf("count otp attempts: %w", err)
	}
	rdb.Expire(ctx, attKey, otpTTL)
	if attempts > otpMaxAttempts {
		rdb.Del(ctx, codeKey, attKey)
		return errs.NewTooManyRequestsError("Too many wrong attempts. Request a new OTP")
	}
	if !hmac.Equal(stored, a.otpHash(phone, code)) {
		return errs.BadRequest("OTP_INVALID", "Incorrect OTP")
	}
	return nil
}

// VerifyOTP checks the code, creates the account on first login (consent required)
// and starts a session. Staff with TOTP enabled get a challenge token instead.
func (a *AuthService) VerifyOTP(ctx context.Context, in VerifyOTPInput) (*LoginResult, error) {
	rdb := a.server.Redis
	codeKey, attKey, _, _ := otpKeys(in.Phone)

	if err := a.checkOTP(ctx, in.Phone, in.Code); err != nil {
		return nil, err
	}

	user, err := a.users.FindByPhone(ctx, in.Phone)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if !in.Consent {
			// The code stays valid so the client can resend it with consent.
			return nil, errs.BadRequest("CONSENT_REQUIRED", "Please accept the terms and privacy policy to continue")
		}
		user, err = a.users.Create(ctx, in.Phone, ConsentVersion, in.MarketingConsent)
		if err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	case user.ConsentVersion == nil || *user.ConsentVersion != ConsentVersion:
		// Created by staff for a phone/WhatsApp order (consent still owed on first own login), or the
		// privacy notice changed since they agreed: ask again, as with a new account.
		if !in.Consent {
			return nil, errs.BadRequest("CONSENT_REQUIRED", "Please accept the terms and privacy policy to continue")
		}
		if err := a.users.RecordConsent(ctx, user.ID, ConsentVersion, in.MarketingConsent); err != nil {
			return nil, err
		}
	}

	rdb.Del(ctx, codeKey, attKey)

	if user.IsBlocked {
		return nil, errs.NewForbiddenError("This account is blocked. Contact customer care", true)
	}

	if model.IsStaff(user.Role) && user.TOTPEnabled {
		challenge, err := token.IssueChallenge(a.server.Config.Auth.SecretKey, user.ID, challengeTTL)
		if err != nil {
			return nil, err
		}
		return &LoginResult{TOTPRequired: true, ChallengeToken: challenge}, nil
	}

	res, err := a.startSession(ctx, user, false, in.Client)
	if err != nil {
		return nil, err
	}
	res.TOTPSetupRequired = model.IsStaff(user.Role)
	return res, nil
}

// VerifyTOTP completes staff login after the phone OTP.
func (a *AuthService) VerifyTOTP(ctx context.Context, challenge, code string, client ClientInfo) (*LoginResult, error) {
	userID, err := token.ParseChallenge(a.server.Config.Auth.SecretKey, challenge)
	if err != nil {
		return nil, errs.NewUnauthorizedError("Login expired. Start again", true)
	}
	user, err := a.users.FindByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !model.IsStaff(user.Role) || !user.TOTPEnabled || user.IsBlocked {
		return nil, errs.NewUnauthorizedError("Unauthorized", false)
	}
	if err := a.checkTOTP(ctx, user, code); err != nil {
		return nil, err
	}
	return a.startSession(ctx, user, true, client)
}

func (a *AuthService) checkTOTP(ctx context.Context, user *model.User, code string) error {
	ok, err := ratelimit.Allow(ctx, a.server.Redis, "totp:att:"+user.ID.String(), totpMaxAttempts, challengeTTL)
	if err != nil {
		return err
	}
	if !ok {
		return errs.NewTooManyRequestsError("Too many attempts. Wait 5 minutes")
	}
	secret, err := a.box.Open(user.TOTPSecretEnc)
	if err != nil {
		return fmt.Errorf("decrypt totp secret: %w", err)
	}
	if !totp.Validate(code, string(secret)) {
		return errs.BadRequest("TOTP_INVALID", "Incorrect authenticator code")
	}
	// A code is valid for ~90 s; refuse to accept the same one twice.
	fresh, err := a.server.Redis.SetNX(ctx, "totp:used:"+user.ID.String()+":"+code, 1, 2*time.Minute).Result()
	if err != nil {
		return err
	}
	if !fresh {
		return errs.BadRequest("TOTP_REUSED", "This code was already used. Wait for the next one")
	}
	return nil
}

// SetupTOTP creates a new (not yet enabled) authenticator secret for a staff user.
func (a *AuthService) SetupTOTP(ctx context.Context, userID uuid.UUID) (url, secret string, err error) {
	user, err := a.users.FindByID(ctx, userID)
	if err != nil {
		return "", "", err
	}
	if !model.IsStaff(user.Role) {
		return "", "", errs.NewForbiddenError("Only staff accounts use an authenticator", true)
	}
	if user.TOTPEnabled {
		return "", "", errs.BadRequest("TOTP_ALREADY_ENABLED", "Authenticator is already set up")
	}
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "Reet Admin", AccountName: user.Phone})
	if err != nil {
		return "", "", err
	}
	sealed, err := a.box.Seal([]byte(key.Secret()))
	if err != nil {
		return "", "", err
	}
	if err := a.users.SetTOTP(ctx, user.ID, sealed, false); err != nil {
		return "", "", err
	}
	return key.URL(), key.Secret(), nil
}

// ConfirmTOTP enables the authenticator and swaps the caller's session for an MFA one.
func (a *AuthService) ConfirmTOTP(
	ctx context.Context, userID uuid.UUID, code, oldRefresh string, client ClientInfo,
) (*LoginResult, error) {
	user, err := a.users.FindByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user.TOTPEnabled || user.TOTPSecretEnc == nil {
		return nil, errs.BadRequest("TOTP_NOT_PENDING", "Start authenticator setup first")
	}
	if err := a.checkTOTP(ctx, user, code); err != nil {
		return nil, err
	}
	if err := a.users.SetTOTP(ctx, user.ID, user.TOTPSecretEnc, true); err != nil {
		return nil, err
	}
	if oldRefresh != "" {
		_ = a.sessions.RevokeByHash(ctx, hashToken(oldRefresh))
	}
	return a.startSession(ctx, user, true, client)
}

// Refresh rotates the refresh token. Presenting an already-rotated token is treated
// as theft: every session of that user is revoked.
func (a *AuthService) Refresh(ctx context.Context, refresh string, client ClientInfo) (*LoginResult, error) {
	unauthorized := errs.NewUnauthorizedError("Session expired. Log in again", true)
	if refresh == "" {
		return nil, unauthorized
	}
	sess, err := a.sessions.FindByHash(ctx, hashToken(refresh))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, unauthorized
	}
	if err != nil {
		return nil, err
	}
	if sess.RevokedAt != nil {
		a.server.Logger.Warn().Str("user_id", sess.UserID.String()).Msg("refresh token reuse detected; revoking all sessions")
		if err := a.sessions.RevokeAllForUser(ctx, sess.UserID); err != nil {
			return nil, err
		}
		return nil, unauthorized
	}
	if time.Now().After(sess.ExpiresAt) {
		return nil, unauthorized
	}
	won, err := a.sessions.Revoke(ctx, sess.ID)
	if err != nil {
		return nil, err
	}
	if !won { // a concurrent refresh already rotated it
		return nil, unauthorized
	}
	user, err := a.users.FindByID(ctx, sess.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, unauthorized
	}
	if err != nil {
		return nil, err
	}
	if user.IsBlocked {
		return nil, errs.NewForbiddenError("This account is blocked. Contact customer care", true)
	}
	// MFA only carries over while the user is still staff.
	return a.startSession(ctx, user, sess.MFA && model.IsStaff(user.Role), client)
}

func (a *AuthService) Logout(ctx context.Context, refresh string) error {
	if refresh == "" {
		return nil
	}
	return a.sessions.RevokeByHash(ctx, hashToken(refresh))
}

func (a *AuthService) startSession(ctx context.Context, user *model.User, mfa bool, client ClientInfo) (*LoginResult, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	refresh := base64.RawURLEncoding.EncodeToString(raw)

	ttl := customerRefreshTTL
	if model.IsStaff(user.Role) {
		ttl = staffRefreshTTL
	}
	expiresAt := time.Now().Add(ttl)
	if err := a.sessions.Create(ctx, user.ID, hashToken(refresh), mfa, expiresAt, client.UserAgent, client.IP); err != nil {
		return nil, err
	}

	access, err := token.IssueAccess(a.server.Config.Auth.SecretKey, user.ID, user.Role, mfa, AccessTTL)
	if err != nil {
		return nil, err
	}
	return &LoginResult{
		AccessToken:      access,
		ExpiresIn:        int(AccessTTL.Seconds()),
		User:             user,
		RefreshToken:     refresh,
		RefreshExpiresAt: expiresAt,
	}, nil
}

func hashToken(t string) []byte {
	h := sha256.Sum256([]byte(t))
	return h[:]
}

// DeleteAccount erases a customer's account once they confirm with an OTP sent to their phone.
// It is refused while an order or return is still open, and for staff (a super admin removes those).
// ponytail: access tokens already issued stay valid until they expire (15 min); the client drops them.
func (a *AuthService) DeleteAccount(ctx context.Context, userID uuid.UUID, code string) error {
	var phone string
	err := pgx.BeginFunc(ctx, a.server.DB.Pool, func(tx pgx.Tx) error {
		users := a.users.WithTx(tx)
		// The lock also waits out an order being placed for this customer.
		user, err := users.Lock(ctx, userID)
		if err != nil {
			return err
		}
		if model.IsStaff(user.Role) {
			return errs.NewForbiddenError("Staff accounts are closed by a super admin", true)
		}
		open, err := users.HasOpenOrders(ctx, userID)
		if err != nil {
			return err
		}
		if open {
			return errs.NewConflictError("OPEN_ORDERS",
				"You have an order or return in progress. You can delete your account once it is complete")
		}
		if err := a.checkOTP(ctx, user.Phone, code); err != nil {
			return err
		}
		products, err := users.Anonymize(ctx, userID)
		if err != nil {
			return err
		}
		reviews := a.reviews.WithTx(tx)
		for _, id := range products {
			if err := reviews.Rerate(ctx, id); err != nil {
				return err
			}
		}
		phone = user.Phone
		return nil
	})
	if err != nil {
		return err
	}
	codeKey, attKey, _, _ := otpKeys(phone)
	a.server.Redis.Del(ctx, codeKey, attKey)
	return nil
}
