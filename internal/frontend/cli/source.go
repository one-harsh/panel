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
			display:  displayFor(c.stdout),
			trailer:  c.operator.Trailer,
			retry:    c.wiring.PublishRetry,
			logger:   c.logger,
			out:      c.stdout,
		}, nil
	}
	return newAdapterSource(ctx, c, c.options.request)
}

// request is the message to mark as seen, or empty.
func newAdapterSource(ctx context.Context, c sourceConfig, request string) (*adapterSource, error) {
	surface := c.operator.Surfaces[c.options.surface]
	client, err := c.wiring.Adapter(ctx, surface, c.logger)
	if err != nil {
		return nil, err
	}
	if !surface.Acknowledges() {
		request = ""
	}
	return &adapterSource{
		client:     client,
		reader:     c.git,
		repository: c.options.repository,
		change:     c.options.change,
		request:    request,
		trailer:    c.operator.Trailer,
		retry:      c.wiring.PublishRetry,
		logger:     c.logger,
	}, nil
}
