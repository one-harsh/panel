package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/one-harsh/panel/adapters/internal/transport"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const maxPages = 1000

func (c *Client) pages(ctx context.Context, path string, each func(page []byte) error) error {
	next, err := transport.Resolve(c.api, path, url.Values{"per_page": {"100"}})
	if err != nil {
		return err
	}
	for page := 0; next != nil; page++ {
		if page == maxPages {
			return &surfacev1.CouldNotRead{Message: fmt.Sprintf("GET %s: more than %d pages", path, maxPages)}
		}
		r := request{method: http.MethodGet, target: next}
		header, body, err := c.send(ctx, r, nil)
		if err != nil {
			return err
		}
		if err := each(body); err != nil {
			return decodeFailure(r, err)
		}
		if next, err = nextPage(next, header); err != nil {
			return &surfacev1.CouldNotRead{Message: fmt.Sprintf("%s: GitHub named %s", r, transport.Bounded(err.Error()))}
		}
	}
	return nil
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

func nextPage(page *url.URL, header http.Header) (*url.URL, error) {
	for _, value := range header.Values("Link") {
		for _, link := range strings.Split(value, ",") {
			target, params, found := strings.Cut(strings.TrimSpace(link), ";")
			if !found || !strings.Contains(params, `rel="next"`) {
				continue
			}
			next, err := page.Parse(strings.Trim(strings.TrimSpace(target), "<>"))
			if err != nil {
				return nil, fmt.Errorf("a next page %q: %w", target, err)
			}
			// The token goes with every page, so a page elsewhere is never
			// asked for.
			if !transport.SameOrigin(next, page) {
				return nil, fmt.Errorf("a next page on %s, not on %s", next.Host, page.Host)
			}
			return next, nil
		}
	}
	return nil, nil
}
