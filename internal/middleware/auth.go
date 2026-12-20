package middleware

import (
	"slices"

	"github.com/golang-jwt/jwt/v5"
	echojwt "github.com/labstack/echo-jwt/v4"
	"github.com/labstack/echo/v4"

	"reet/backend/internal/errs"
	"reet/backend/internal/lib/token"
	"reet/backend/internal/model"
	"reet/backend/internal/server"
)

const MFAKey = "mfa"

type AuthMiddleware struct {
	server *server.Server
	jwt    echo.MiddlewareFunc
}

func NewAuthMiddleware(s *server.Server) *AuthMiddleware {
	return &AuthMiddleware{
		server: s,
		jwt: echojwt.WithConfig(echojwt.Config{
			SigningKey:    []byte(s.Config.Auth.SecretKey),
			SigningMethod: jwt.SigningMethodHS256.Alg(),
			NewClaimsFunc: func(echo.Context) jwt.Claims { return new(token.AccessClaims) },
			SuccessHandler: func(c echo.Context) {
				t, ok := c.Get("user").(*jwt.Token)
				if !ok {
					return
				}
				if claims, ok := t.Claims.(*token.AccessClaims); ok {
					c.Set(UserIDKey, claims.Subject)
					c.Set(UserRoleKey, claims.Role)
					c.Set(MFAKey, claims.MFA)
				}
			},
			ErrorHandler: func(echo.Context, error) error {
				return errs.NewUnauthorizedError("Unauthorized", false)
			},
		}),
	}
}

// RequireAuth accepts a valid Bearer access token and puts user_id, user_role and mfa on the context.
func (a *AuthMiddleware) RequireAuth(next echo.HandlerFunc) echo.HandlerFunc {
	return a.jwt(func(c echo.Context) error {
		if GetUserID(c) == "" {
			return errs.NewUnauthorizedError("Unauthorized", false)
		}
		return next(c)
	})
}

// RequireStaff allows any staff role that has passed TOTP in this session.
func (a *AuthMiddleware) RequireStaff(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		if !model.IsStaff(GetUserRole(c)) {
			return errs.NewForbiddenError("Forbidden", false)
		}
		if mfa, _ := c.Get(MFAKey).(bool); !mfa {
			code := "TOTP_REQUIRED"
			return &errs.HTTPError{Code: code, Message: "Set up and use your authenticator to access admin", Status: 403, Override: true}
		}
		return next(c)
	}
}

// RequireRole allows only the listed roles. Use after RequireAuth.
func (a *AuthMiddleware) RequireRole(roles ...string) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			if !slices.Contains(roles, GetUserRole(c)) {
				return errs.NewForbiddenError("You don't have access to this", true)
			}
			return next(c)
		}
	}
}
