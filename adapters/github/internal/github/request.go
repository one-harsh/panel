package github

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/one-harsh/panel/adapters/internal/transport"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const apiVersion = "2022-11-28"

type request struct {
	method string
	target *url.URL
}

func (r request) String() string { return r.method + " " + r.target.Path }

func (c *Client) send(ctx context.Context, r request, body []byte) (http.Header, []byte, error) {
	var sent io.Reader
	if body != nil {
		sent = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, r.method, r.target.String(), sent)
	if err != nil {
		return nil, nil, &surfacev1.CouldNotRead{Message: fmt.Sprintf("%s: %v", r, err)}
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", "panel-github")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	answer, err := transport.Do(c.http, req)
	if err != nil {
		return nil, nil, err
	}
	if !answer.Succeeded() {
		return nil, nil, failure(r, answer.Status, answer.Header, answer.Body)
	}
	return answer.Header, answer.Body, nil
}

func failure(r request, status int, header http.Header, body []byte) error {
	message := fmt.Sprintf("%s: %d %s", r, status, http.StatusText(status))
	if text := hostText(body); text != "" {
		message += ": " + text
	}
	switch {
	// Panel retries a retryable answer within its own bound, so a rate limit
	// is answered at once rather than waited out here. GitHub answers a
	// primary limit spent, or a secondary limit, with a 403.
	case status == http.StatusTooManyRequests, status == http.StatusForbidden && limited(header):
		return &surfacev1.CouldNotRead{Retryable: true, Message: message + " (GitHub's rate limit)"}
	case status == http.StatusUnauthorized:
		return &surfacev1.NotPermitted{Message: message + " (GitHub refused the App's credential, even once made again)"}
	case status == http.StatusForbidden:
		return &surfacev1.NotPermitted{Message: message}
	case status == http.StatusNotFound || status == http.StatusGone:
		return &surfacev1.NotThisAdapters{Message: message}
	case status >= 500:
		return &surfacev1.CouldNotRead{Retryable: true, Message: message}
	case status == http.StatusUnprocessableEntity:
		return &Refused{Failure: &surfacev1.CouldNotRead{Message: message}}
	default:
		return &surfacev1.CouldNotRead{Message: message}
	}
}

// GitHub read what was sent and would not take it, so sent otherwise it may.
type Refused struct {
	Failure error
}

func (r *Refused) Error() string { return r.Failure.Error() }
func (r *Refused) Unwrap() error { return r.Failure }

func limited(header http.Header) bool {
	return header.Get("X-RateLimit-Remaining") == "0" || header.Get("Retry-After") != ""
}

func hostText(body []byte) string {
	var answer struct {
		Message string `json:"message"`
		// Which field was refused, and why, is only here: an object for each,
		// or on some calls a plain string.
		Errors []json.RawMessage `json:"errors"`
	}
	if json.Unmarshal(body, &answer) != nil {
		return ""
	}
	said := answer.Message
	for _, raw := range answer.Errors {
		var refusal struct {
			Field   string `json:"field"`
			Message string `json:"message"`
		}
		var plain string
		if json.Unmarshal(raw, &plain) != nil && json.Unmarshal(raw, &refusal) == nil {
			plain = strings.TrimSpace(refusal.Field + " " + refusal.Message)
		}
		if plain != "" {
			said += "; " + plain
		}
	}
	return transport.Bounded(said)
}

func (c *Client) call(ctx context.Context, method, path string, body []byte, into any) error {
	target, err := transport.Resolve(c.api, path, nil)
	if err != nil {
		return err
	}
	r := request{method: method, target: target}
	_, got, err := c.send(ctx, r, body)
	if err != nil || into == nil {
		return err
	}
	return decode(r, got, into)
}

func decode(r request, body []byte, into any) error {
	if err := json.Unmarshal(body, into); err != nil {
		return decodeFailure(r, err)
	}
	return nil
}

func decodeFailure(r request, err error) error {
	return &surfacev1.CouldNotRead{Message: fmt.Sprintf("%s: GitHub's answer could not be read: %v", r, err)}
}
