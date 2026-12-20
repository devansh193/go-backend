package repository

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"reet/backend/internal/model"
)

const userCols = `id, created_at, updated_at, phone, name, email, role, is_blocked, rto_count,
	consent_version, consent_at, marketing_consent, totp_secret_enc, totp_enabled, deleted_at`

type UserRepository struct{ db DBTX }

func (r *UserRepository) WithTx(tx pgx.Tx) *UserRepository { return &UserRepository{db: tx} }

// Lock reads the user and holds a row lock until the transaction ends, serialising that
// user's checkouts.
func (r *UserRepository) Lock(ctx context.Context, id uuid.UUID) (*model.User, error) {
	return getOne[model.User](ctx, r.db, `SELECT `+userCols+` FROM users WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, id)
}

// CreateCustomer adds a customer from a phone or WhatsApp order. No consent is recorded:
// they give it on their first own login.
func (r *UserRepository) CreateCustomer(ctx context.Context, phone string, name *string) (*model.User, error) {
	return getOne[model.User](ctx, r.db, `INSERT INTO users (phone, name) VALUES ($1, $2) RETURNING `+userCols, phone, name)
}

func (r *UserRepository) FindByPhone(ctx context.Context, phone string) (*model.User, error) {
	return getOne[model.User](ctx, r.db, `SELECT `+userCols+` FROM users WHERE phone = $1 AND deleted_at IS NULL`, phone)
}

func (r *UserRepository) FindByID(ctx context.Context, id uuid.UUID) (*model.User, error) {
	return getOne[model.User](ctx, r.db, `SELECT `+userCols+` FROM users WHERE id = $1 AND deleted_at IS NULL`, id)
}

func (r *UserRepository) Create(ctx context.Context, phone, consentVersion string, marketing bool) (*model.User, error) {
	return getOne[model.User](ctx, r.db, `
		INSERT INTO users (phone, consent_version, consent_at, marketing_consent)
		VALUES ($1, $2, $3, $4)
		RETURNING `+userCols, phone, consentVersion, time.Now(), marketing)
}

func (r *UserRepository) RecordConsent(ctx context.Context, id uuid.UUID, version string, marketing bool) error {
	_, err := r.db.Exec(ctx, `UPDATE users SET consent_version = $2, consent_at = now(), marketing_consent = $3
		WHERE id = $1`, id, version, marketing)
	return err
}

// UpdateProfile sets only the non-nil fields.
func (r *UserRepository) UpdateProfile(ctx context.Context, id uuid.UUID, name, email *string, marketing *bool) (*model.User, error) {
	return getOne[model.User](ctx, r.db, `
		UPDATE users SET
			name = COALESCE($2, name),
			email = COALESCE($3, email),
			marketing_consent = COALESCE($4, marketing_consent)
		WHERE id = $1 AND deleted_at IS NULL
		RETURNING `+userCols, id, name, email, marketing)
}

func (r *UserRepository) ListStaff(ctx context.Context) ([]model.User, error) {
	return getAll[model.User](ctx, r.db, `SELECT `+userCols+` FROM users
		WHERE role <> 'customer' AND deleted_at IS NULL ORDER BY created_at`)
}

func (r *UserRepository) SetRole(ctx context.Context, id uuid.UUID, role string) (*model.User, error) {
	return getOne[model.User](ctx, r.db, `UPDATE users SET role = $2 WHERE id = $1 AND deleted_at IS NULL
		RETURNING `+userCols, id, role)
}

func (r *UserRepository) SetTOTP(ctx context.Context, id uuid.UUID, secretEnc []byte, enabled bool) error {
	_, err := r.db.Exec(ctx, `UPDATE users SET totp_secret_enc = $2, totp_enabled = $3 WHERE id = $1`, id, secretEnc, enabled)
	return err
}

type SessionRepository struct{ db DBTX }

func (r *SessionRepository) Create(
	ctx context.Context, userID uuid.UUID, hash []byte, mfa bool, expiresAt time.Time, userAgent, ip string,
) error {
	_, err := r.db.Exec(ctx, `
		INSERT INTO sessions (user_id, refresh_token_hash, mfa, expires_at, user_agent, ip)
		VALUES ($1, $2, $3, $4, $5, $6)`, userID, hash, mfa, expiresAt, userAgent, ip)
	return err
}

func (r *SessionRepository) FindByHash(ctx context.Context, hash []byte) (*model.Session, error) {
	return getOne[model.Session](ctx, r.db, `
		SELECT id, user_id, mfa, expires_at, revoked_at FROM sessions WHERE refresh_token_hash = $1`, hash)
}

// Revoke reports false when the session was already revoked (lost a concurrent refresh).
func (r *SessionRepository) Revoke(ctx context.Context, id uuid.UUID) (bool, error) {
	tag, err := r.db.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`, id)
	return tag.RowsAffected() == 1, err
}

func (r *SessionRepository) RevokeByHash(ctx context.Context, hash []byte) error {
	_, err := r.db.Exec(ctx, `UPDATE sessions SET revoked_at = now()
		WHERE refresh_token_hash = $1 AND revoked_at IS NULL`, hash)
	return err
}

func (r *SessionRepository) RevokeAllForUser(ctx context.Context, userID uuid.UUID) error {
	_, err := r.db.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, userID)
	return err
}
