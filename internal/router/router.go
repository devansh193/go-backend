package router

import (
	"net/http"
	"strings"

	"github.com/labstack/echo/v4"
	echoMiddleware "github.com/labstack/echo/v4/middleware"
	"golang.org/x/time/rate"

	"reet/backend/internal/handler"
	"reet/backend/internal/middleware"
	"reet/backend/internal/repository"
	"reet/backend/internal/server"
)

// Routes is everything a module's register function needs.
type Routes struct {
	API   *echo.Group // /api/v1, public
	Admin *echo.Group // /api/v1/admin: auth + staff with TOTP + audit log
	MW    *middleware.Middlewares
	H     *handler.Handlers
}

func NewRouter(s *server.Server, h *handler.Handlers, repos *repository.Repositories) *echo.Echo {
	middlewares := middleware.NewMiddlewares(s, repos)

	router := echo.New()

	router.HTTPErrorHandler = middlewares.Global.GlobalErrorHandler
	// Trust X-Forwarded-For only from private-network proxies (the load balancer).
	router.IPExtractor = echo.ExtractIPFromXFFHeader()

	// global middlewares
	router.Use(
		echoMiddleware.RateLimiterWithConfig(echoMiddleware.RateLimiterConfig{
			Store: echoMiddleware.NewRateLimiterMemoryStore(rate.Limit(20)),
			DenyHandler: func(c echo.Context, identifier string, err error) error {
				// Record rate limit hit metrics
				if rateLimitMiddleware := middlewares.RateLimit; rateLimitMiddleware != nil {
					rateLimitMiddleware.RecordRateLimitHit(c.Path())
				}

				s.Logger.Warn().
					Str("request_id", middleware.GetRequestID(c)).
					Str("identifier", identifier).
					Str("path", c.Path()).
					Str("method", c.Request().Method).
					Str("ip", c.RealIP()).
					Msg("rate limit exceeded")

				return echo.NewHTTPError(http.StatusTooManyRequests, "Rate limit exceeded")
			},
		}),
		middlewares.Global.CORS(),
		middlewares.Global.Secure(),
		// 1 MB for JSON; CSV import routes skip this and set their own limit.
		echoMiddleware.BodyLimitWithConfig(echoMiddleware.BodyLimitConfig{
			Limit:   "1M",
			Skipper: func(c echo.Context) bool { return strings.HasSuffix(c.Path(), "/import") },
		}),
		middleware.RequestID(),
		middlewares.Tracing.NewRelicMiddleware(),
		middlewares.Tracing.EnhanceTracing(),
		middlewares.ContextEnhancer.EnhanceContext(),
		middlewares.Global.RequestLogger(),
		middlewares.Global.Recover(),
	)

	// register system routes
	registerSystemRoutes(router, h)

	// register versioned routes
	api := router.Group("/api/v1")
	r := &Routes{
		API:   api,
		Admin: api.Group("/admin", middlewares.Auth.RequireAuth, middlewares.Auth.RequireStaff, middlewares.Audit.Log),
		MW:    middlewares,
		H:     h,
	}
	registerAuthRoutes(r)
	registerUserRoutes(r)
	registerCatalogRoutes(r)
	registerShopRoutes(r)
	registerOrderRoutes(r)
	registerReturnRoutes(r)
	registerReviewRoutes(r)
	registerContentRoutes(r)
	registerGrievanceRoutes(r)
	registerReportRoutes(r)
	registerCustomerRoutes(r)

	return router
}
