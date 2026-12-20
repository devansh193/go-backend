// Package token issues and parses the JWTs Reet uses: short-lived access tokens
// and the TOTP challenge token staff get between phone OTP and TOTP.
package token

import (
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	typAccess    = "access"
	typChallenge = "totp_challenge"
)

var errWrongType = errors.New("wrong token type")

type AccessClaims struct {
	Role string `json:"role"`
	MFA  bool   `json:"mfa"`
	Typ  string `json:"typ"`
	jwt.RegisteredClaims
}

// Validate is called by the jwt parser; it stops a challenge token being used as an access token.
func (c AccessClaims) Validate() error {
	if c.Typ != typAccess {
		return errWrongType
	}
	return nil
}

type ChallengeClaims struct {
	Typ string `json:"typ"`
	jwt.RegisteredClaims
}

func (c ChallengeClaims) Validate() error {
	if c.Typ != typChallenge {
		return errWrongType
	}
	return nil
}

func IssueAccess(secret string, userID uuid.UUID, role string, mfa bool, ttl time.Duration) (string, error) {
	now := time.Now()
	claims := AccessClaims{
		Role: role,
		MFA:  mfa,
		Typ:  typAccess,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
}

func IssueChallenge(secret string, userID uuid.UUID, ttl time.Duration) (string, error) {
	now := time.Now()
	claims := ChallengeClaims{
		Typ: typChallenge,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
}

// ParseChallenge returns the user id inside a valid, unexpired challenge token.
func ParseChallenge(secret, raw string) (uuid.UUID, error) {
	claims := &ChallengeClaims{}
	_, err := jwt.ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) {
		return []byte(secret), nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))
	if err != nil {
		return uuid.Nil, err
	}
	return uuid.Parse(claims.Subject)
}
