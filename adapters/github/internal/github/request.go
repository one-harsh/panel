package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const (
	maxBody     = 64 << 20
	apiVersion  = "2022-11-28"
	hostTextCap = 200
)

type request struct {
	method string
	target *url.URL
}

func (r request) String() string { return r.method + " " + r.target.Path }

func (c *Client) resolve(path string, query url.Values) (*url.URL, error) {
	target, err := url.Parse(c.api.String() + path)
	if err != nil {
		return nil, &surfacev1.CouldNotRead{Message: fmt.Sprintf("the request %s: %v", path, err)}
	}
	asked := target.Query()
	for name, values := range query {
		asked[name] = values
	}
	target.RawQuery = asked.Encode()
	return target, nil
}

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
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, unsent(r, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, nil, &surfacev1.CouldNotRead{Retryable: true, Message: fmt.Sprintf("%s: reading the answer: %v", r, err)}
	}
	if len(data) > maxBody {
		return nil, nil, &surfacev1.CouldNotRead{Message: fmt.Sprintf("%s: the answer is over %d bytes", r, maxBody)}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, failure(r, resp.StatusCode, resp.Header, data)
	}
	return resp.Header, data, nil
}

func unsent(r request, err error) error {
	var (
		refused *surfacev1.NotPermitted
		unread  *surfacev1.CouldNotRead
		unknown *surfacev1.NotThisAdapters
		failed  *url.Error
	)
	switch {
	case errors.As(err, &refused):
		return refused
	case errors.As(err, &unread):
		return unread
	case errors.As(err, &unknown):
		return unknown
	}
	if errors.As(err, &failed) {
		err = failed.Err
	}
	return &surfacev1.CouldNotRead{Retryable: true, Message: fmt.Sprintf("%s: %v", r, err)}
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
	return bounded(said)
}

// What GitHub says about a failure is its text, not Panel's: bounded, and
// passed on only for the operator to read.
func bounded(said string) string {
	text := []rune(strings.TrimSpace(said))
	if len(text) > hostTextCap {
		return string(text[:hostTextCap]) + "…"
	}
	return string(text)
}

func (c *Client) call(ctx context.Context, method, path string, body []byte, into any) error {
	target, err := c.resolve(path, nil)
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
