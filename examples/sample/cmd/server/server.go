package server

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/bezmoradi/proctor/examples/sample/internal/adapters/handlers/auth"
	"github.com/bezmoradi/proctor/examples/sample/internal/adapters/handlers/health"
	"github.com/bezmoradi/proctor/examples/sample/internal/adapters/handlers/middleware"
	"github.com/bezmoradi/proctor/examples/sample/internal/core/shared"
)

func Serve(ctx context.Context, app http.Handler, patterns []string, logger shared.Logger, checks ...health.Check) error {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	authConfig, err := auth.LoadConfig()
	if err != nil {
		return fmt.Errorf("auth config: %w", err)
	}

	allowedOrigins := middleware.AllowedOrigins()
	crossOrigin, err := middleware.CrossOrigin(allowedOrigins)
	if err != nil {
		return err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", health.Live(logger))
	mux.HandleFunc("/readyz", health.Ready(logger, checks...))

	mux.Handle("/login", otelhttp.NewHandler(middleware.Chain(
		auth.LoginHandler(authConfig, logger),
		middleware.Recover(logger),
		middleware.RequestLogger(logger),
		middleware.CORS(allowedOrigins),
		crossOrigin,
		middleware.MaxBytes(middleware.MaxBodyBytes),
		middleware.RequireJSON,
	), "login"))
	users := otelhttp.NewHandler(middleware.Chain(
		app,
		middleware.Recover(logger),
		middleware.RequestLogger(logger),
		middleware.CORS(allowedOrigins),
		crossOrigin,
		middleware.MaxBytes(middleware.MaxBodyBytes),
		auth.Middleware(authConfig, logger),
		middleware.RequireJSON,
		middleware.Timeout(10*time.Second),
	), "users")
	for _, pattern := range patterns {
		mux.Handle(pattern, users)
	}

	server := &http.Server{
		Addr:         fmt.Sprintf(":%v", port),
		Handler:      middleware.SecurityHeaders(mux),
		IdleTimeout:  time.Minute,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 30 * time.Second,
	}
	logger.Info(ctx, fmt.Sprintf("The API is accessible at http://localhost:%s/api/v1/users", port))

	serveErr := make(chan error, 1)
	go func() { serveErr <- server.ListenAndServe() }()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	return nil
}
