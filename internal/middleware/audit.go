package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"reet/backend/internal/errs"
	"reet/backend/internal/repository"
	"reet/backend/internal/server"
)

const maxAuditBody = 64 << 10

type AuditMiddleware struct {
	server *server.Server
	audit  *repository.AuditRepository
}

func NewAuditMiddleware(s *server.Server, repo *repository.AuditRepository) *AuditMiddleware {
	return &AuditMiddleware{server: s, audit: repo}
}

// Log records every non-GET request (actor, route, status, JSON body) to audit_logs.
// Use on /admin groups after RequireAuth. Failures to write are logged, never returned.
func (a *AuditMiddleware) Log(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		req := c.Request()
		if req.Method == http.MethodGet || req.Method == http.MethodHead || req.Method == http.MethodOptions {
			return next(c)
		}

		var body []byte
		if strings.HasPrefix(req.Header.Get(echo.HeaderContentType), echo.MIMEApplicationJSON) && req.Body != nil {
			raw, err := io.ReadAll(io.LimitReader(req.Body, maxAuditBody+1))
			if err != nil {
				return err
			}
			req.Body = io.NopCloser(io.MultiReader(bytes.NewReader(raw), req.Body))
			if len(raw) <= maxAuditBody && json.Valid(raw) {
				body = raw
			}
		}

		err := next(c)

		status := c.Response().Status
		if err != nil {
			status = statusOf(err)
		}
		var actor *uuid.UUID
		if id, perr := uuid.Parse(GetUserID(c)); perr == nil {
			actor = &id
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(req.Context()), 3*time.Second)
		defer cancel()
		if werr := a.audit.Insert(ctx, actor, req.Method, c.Path(), req.URL.Path, status, body, c.RealIP()); werr != nil {
			GetLogger(c).Error().Err(werr).Msg("failed to write audit log")
		}
		return err
	}
}

func statusOf(err error) int {
	var he *errs.HTTPError
	if errors.As(err, &he) {
		return he.Status
	}
	var ee *echo.HTTPError
	if errors.As(err, &ee) {
		return ee.Code
	}
	return http.StatusInternalServerError
}
