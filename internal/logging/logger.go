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
	return contextlogging.New(cfg)
}

func Nop() *Logger {
	return contextlogging.Nop()
}

func Bind(ctx context.Context, fields ...Field) context.Context {
	return contextlogging.Bind(ctx, fields...)
}
