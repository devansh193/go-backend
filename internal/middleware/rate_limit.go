package middleware

import (
	"time"

	"github.com/labstack/echo/v4"

	"reet/backend/internal/errs"
	"reet/backend/internal/lib/ratelimit"
	"reet/backend/internal/server"
)

type RateLimitMiddleware struct {
	server *server.Server
}

func NewRateLimitMiddleware(s *server.Server) *RateLimitMiddleware {
	return &RateLimitMiddleware{
		server: s,
	}
}

func (r *RateLimitMiddleware) RecordRateLimitHit(endpoint string) {
	if r.server.LoggerService != nil && r.server.LoggerService.GetApplication() != nil {
		r.server.LoggerService.GetApplication().RecordCustomEvent("RateLimitHit", map[string]interface{}{
			"endpoint": endpoint,
		})
	}
}

// PerIP limits a route to limit requests per window per client IP, counted in Redis so
// the limit holds across instances. If Redis is down the request is let through.
func (r *RateLimitMiddleware) PerIP(name string, limit int64, window time.Duration) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			ok, err := ratelimit.Allow(c.Request().Context(), r.server.Redis, "rl:"+name+":"+c.RealIP(), limit, window)
			if err != nil {
				GetLogger(c).Error().Err(err).Msg("rate limit check failed; allowing request")
				return next(c)
			}
			if !ok {
				r.RecordRateLimitHit(c.Path())
				return errs.NewTooManyRequestsError("Too many requests. Try again later")
			}
			return next(c)
		}
	}
}
