// Package logging is Panel's logging vocabulary: the field keys its log lines
// use, and the few entry points Panel needs from its logging library. It adds
// no behavior of its own, and it is the only package that imports that
// library.
package logging

import (
	"context"

	contextlogging "github.com/one-harsh/context-logging"
)

type (
	Logger      = contextlogging.Logger
	BoundLogger = contextlogging.BoundLogger
	Config      = contextlogging.Config
	Field       = contextlogging.LoggingField
)

const service = "panel"

func New(cfg Config) (*Logger, error) {
	cfg.Service = service
	logger, err := contextlogging.New(cfg)
	if err != nil {
		return nil, err
	}
	// The library's own frame is skipped, so a line names the code that logged it.
	return logger.WithCallerSkip(1), nil
}

func Nop() *Logger {
	return contextlogging.Nop()
}

func Bind(ctx context.Context, fields ...Field) context.Context {
	return contextlogging.Bind(ctx, fields...)
}
