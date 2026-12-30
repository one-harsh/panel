package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/rules/settings"
	"github.com/one-harsh/panel/protocol/surface/v1/client"
)

func Start(ctx context.Context, surface settings.Surface, logger *logging.Logger) (*client.Client, error) {
	mask := newMasker(surface.Environment)
	process, err := launch(ctx, surface, mask, logger)
	if err != nil {
		return nil, err
	}
	calling, err := connect(process, surface.Timeout, mask, logger)
	if err != nil {
		_ = process.Close(context.WithoutCancel(ctx))
		return nil, err
	}
	return calling, nil
}

// Panel's own terminal adapter holds no credential, so it is given what a
// program laying out text for a terminal reads, and nothing it says needs
// masking.
var terminalEnvironment = []string{"PATH", "HOME", "TERM", "COLORTERM", "NO_COLOR", "COLORFGBG"}

// TODO: the bound on each call to the terminal adapter is a first guess;
// measurement settles it.
const terminalTimeout = 30 * time.Second

// Its warnings go to Panel's standard error as it wrote them, since it is
// Panel's own program and the person running the review reads them there.
func StartTerminal(ctx context.Context, command []string, stderr io.Writer, logger *logging.Logger) (*client.Client, error) {
	log := logger.WithContext(ctx)
	process, err := run(program{command: command, env: present(terminalEnvironment), stderr: stderr, flush: func() {}, said: func() string { return "" }, timeout: terminalTimeout}, log)
	if err != nil {
		return nil, err
	}
	calling, err := connect(process, terminalTimeout, masker{}, logger)
	if err != nil {
		_ = process.Close(context.WithoutCancel(ctx))
		return nil, err
	}
	return calling, nil
}

// An adapter gets the variables listed and nothing else of Panel's environment:
// an empty list is an empty environment, never Panel's own.
func present(names []string) []string {
	env := []string{}
	for _, name := range names {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// A scenario's seam: it hands over a connection of its own in place of a
// started program.
func Connect(conn Conn, surface settings.Surface, logger *logging.Logger) (*client.Client, error) {
	return connect(conn, surface.Timeout, newMasker(surface.Environment), logger)
}

// Every word an adapter sent, its errors' messages included, reaches Panel's
// output only as masked, untrusted text.
func connect(conn Conn, timeout time.Duration, mask masker, logger *logging.Logger) (*client.Client, error) {
	return client.New(conn, client.Options{
		Timeout: timeout,
		Observe: func(ctx context.Context, method string, id json.RawMessage, err error) error {
			log := logger.WithContext(logging.Bind(ctx, logging.Call(method, string(id))...))
			if err != nil {
				log.Warn("adapter call failed", logging.Error(mask.err(err)))
				return mask.err(fmt.Errorf("surface adapter: %s: %w", method, err))
			}
			log.Info("adapter answered")
			return nil
		},
	})
}
