package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/one-harsh/panel/adapters/internal/transport"
)

func (c *Client) pages(ctx context.Context, path string, each func(page []byte) error) error {
	first, err := transport.Resolve(c.api, path, url.Values{"per_page": {"100"}})
	if err != nil {
		return err
	}
	return transport.Pages(first, func(page *url.URL) (http.Header, error) {
		r := request{method: http.MethodGet, target: page}
		header, body, err := c.send(ctx, r, nil)
		if err != nil {
			return nil, err
		}
		if err := each(body); err != nil {
			return nil, decodeFailure(r, err)
		}
		return header, nil
	})
}

func collect[T any](into *[]T) func([]byte) error {
	return func(page []byte) error {
		var items []T
		if err := json.Unmarshal(page, &items); err != nil {
			return err
		}
		*into = append(*into, items...)
		return nil
	}
}
