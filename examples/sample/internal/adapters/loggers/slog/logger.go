package slog

import (
	"context"
	"log/slog"
	"os"

	"go.opentelemetry.io/contrib/bridges/otelslog"

	"github.com/bezmoradi/proctor/examples/sample/internal/core/shared"
)

const scope = "github.com/bezmoradi/proctor/examples/sample"

type logger struct {
	logger *slog.Logger
}

func New() shared.Logger {
	return logger{
		logger: slog.New(slog.NewMultiHandler(
			slog.NewTextHandler(os.Stdout, nil),
			otelslog.NewHandler(scope),
		)),
	}
}

func (l logger) Info(ctx context.Context, message string, args ...any) {
	l.logger.InfoContext(ctx, message, args...)
}

func (l logger) Warn(ctx context.Context, message string, args ...any) {
	l.logger.WarnContext(ctx, message, args...)
}

func (l logger) Error(ctx context.Context, message string, args ...any) {
	l.logger.ErrorContext(ctx, message, args...)
}
