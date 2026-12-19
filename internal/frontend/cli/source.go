package cli

import (
	"context"
	"io"

	"github.com/one-harsh/panel/internal/convener"
	"github.com/one-harsh/panel/internal/herald"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/rules/settings"
)

// Where the change comes from and where its review goes: the checkout and the
// terminal, or a surface adapter. The front end picks one, once.
type Source interface {
	Read(ctx context.Context) (convener.Request, Publisher, error)
	Close(ctx context.Context) error
}

type sourceConfig struct {
	options  options
	operator settings.Settings
	wiring   Wiring
	git      *repository.Git
	top      string
	logger   *logging.Logger
	stdout   io.Writer
	stderr   io.Writer
}

func newSource(ctx context.Context, c sourceConfig) (Source, error) {
	if c.options.surface == "" {
		return &checkout{
			reader:   c.git,
			worktree: c.git,
			dir:      c.top,
			options:  c.options,
			herald:   herald.New(c.wiring.Terminal, c.operator.Trailer, c.logger),
			out:      c.stdout,
			warn:     c.stderr,
		}, nil
	}
	client, err := c.wiring.Adapter(ctx, c.operator.Surfaces[c.options.surface], c.logger)
	if err != nil {
		return nil, err
	}
	return &adapterSource{
		client:  client,
		reader:  c.git,
		options: c.options,
		trailer: c.operator.Trailer,
		logger:  c.logger,
	}, nil
}
