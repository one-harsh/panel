package cli

import (
	"context"
	"io"

	"github.com/one-harsh/panel/internal/convener"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/rules/settings"
)

// Where the change comes from and where its review goes: the checkout and the
// built-in terminal adapter, or a surface adapter. The front end picks one,
// once.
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
	display  display
	logger   *logging.Logger
	stdout   io.Writer
	stderr   io.Writer
}

func newSource(ctx context.Context, c sourceConfig) (Source, error) {
	if c.options.surface == "" {
		return &terminalSource{
			checkout: &checkout{reader: c.git, worktree: c.git, dir: c.top, options: c.options, warn: c.stderr},
			launcher: c.wiring.Terminal,
			reader:   c.git,
			options:  c.options,
			display:  c.display,
			trailer:  c.operator.Trailer,
			logger:   c.logger,
			out:      c.stdout,
		}, nil
	}
	client, err := c.wiring.Adapter(ctx, c.operator.Surfaces[c.options.surface], c.logger)
	if err != nil {
		return nil, err
	}
	return &adapterSource{
		client:     client,
		reader:     c.git,
		repository: c.options.repository,
		change:     c.options.change,
		trailer:    c.operator.Trailer,
		logger:     c.logger,
	}, nil
}
