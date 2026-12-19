package adapter

import (
	"context"
	"encoding/json"
	"fmt"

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
	calling, err := connect(process, surface, mask, logger)
	if err != nil {
		_ = process.Close(context.WithoutCancel(ctx))
		return nil, err
	}
	return calling, nil
}

// A scenario's seam: it hands over a connection of its own in place of a
// started program.
func Connect(conn Conn, surface settings.Surface, logger *logging.Logger) (*client.Client, error) {
	return connect(conn, surface, newMasker(surface.Environment), logger)
}

// Every word an adapter sent, its errors' messages included, reaches Panel's
// output only as masked, untrusted text.
func connect(conn Conn, surface settings.Surface, mask masker, logger *logging.Logger) (*client.Client, error) {
	return client.New(conn, client.Options{
		Timeout: surface.Timeout,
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
