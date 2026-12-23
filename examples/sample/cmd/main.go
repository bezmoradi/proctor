package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/bezmoradi/proctor/examples/sample/cmd/server"
	"github.com/bezmoradi/proctor/examples/sample/configs"
	"github.com/bezmoradi/proctor/examples/sample/internal/adapters/avatars"
	"github.com/bezmoradi/proctor/examples/sample/internal/adapters/brokers/kafka"
	"github.com/bezmoradi/proctor/examples/sample/internal/adapters/events"
	"github.com/bezmoradi/proctor/examples/sample/internal/adapters/handlers/health"
	"github.com/bezmoradi/proctor/examples/sample/internal/adapters/handlers/http"
	"github.com/bezmoradi/proctor/examples/sample/internal/adapters/loggers/slog"
	"github.com/bezmoradi/proctor/examples/sample/internal/adapters/observability"
	"github.com/bezmoradi/proctor/examples/sample/internal/adapters/repositories/postgres"
	"github.com/bezmoradi/proctor/examples/sample/internal/core/shared"
	"github.com/bezmoradi/proctor/examples/sample/internal/core/user/services"
)

const flushTimeout = 5 * time.Second

func init() {
	configs.LoadEnv()
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger := slog.New()
	flush, err := observability.Setup(ctx, logger)
	if err != nil {
		logger.Error(ctx, "otel setup failed; continuing without telemetry", "error", err)
	}

	failure := run(ctx, logger)
	if failure != nil {
		logger.Error(ctx, failure.Error())
	}

	flushCtx, cancel := context.WithTimeout(context.Background(), flushTimeout)
	defer cancel()
	if err := flush(flushCtx); err != nil {
		logger.Error(flushCtx, "otel shutdown failed; telemetry not yet exported may be lost", "error", err)
	}
	if failure != nil {
		os.Exit(1)
	}
}

func run(ctx context.Context, logger shared.Logger) error {
	db, err := postgres.New()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	broker, err := kafka.New()
	if err != nil {
		return err
	}
	defer func() { _ = broker.Close() }()

	avatarSource, err := avatars.New()
	if err != nil {
		return err
	}

	service := services.NewUserService(db).WithPublisher(events.NewPublisher(broker))

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var wg sync.WaitGroup
	wg.Go(func() {
		if err := broker.Consume(ctx, handleEvent(logger)); err != nil {
			cancel(fmt.Errorf("event consumer: %w", err))
		}
	})

	users, patterns := http.NewRouter(service, avatarSource, logger)
	serveErr := server.Serve(ctx, users, patterns, logger, health.Check{Name: "database", Probe: db.Ping})

	cancel(nil)
	wg.Wait()
	if cause := context.Cause(ctx); serveErr == nil && !errors.Is(cause, context.Canceled) {
		return cause
	}
	return serveErr
}

func handleEvent(logger shared.Logger) func(context.Context, []byte) error {
	return func(ctx context.Context, body []byte) error {
		envelope, err := events.Decode(body)
		if err != nil {
			logger.Error(ctx, "dropping malformed event", "error", err, "bytes", len(body))
			return nil
		}
		logger.Info(ctx, "event received", "type", envelope.Type, "id", envelope.ID, "bytes", len(body))
		return nil
	}
}
