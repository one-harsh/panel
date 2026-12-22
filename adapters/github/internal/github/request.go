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
	target.RawQuery = query.Encode()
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
		return nil, nil, failure(r, resp.StatusCode, data)
	}
	return resp.Header, data, nil
}

func unsent(r request, err error) error {
	var (
		refused *surfacev1.NotPermitted
		failed  *url.Error
	)
	if errors.As(err, &refused) {
		return refused
	}
	if errors.As(err, &failed) {
		err = failed.Err
	}
	return &surfacev1.CouldNotRead{Retryable: true, Message: fmt.Sprintf("%s: %v", r, err)}
}

func failure(r request, status int, body []byte) error {
	message := fmt.Sprintf("%s: %d %s", r, status, http.StatusText(status))
	if text := hostText(body); text != "" {
		message += ": " + text
	}
	switch {
	case status == http.StatusUnauthorized:
		return &surfacev1.NotPermitted{Message: message + " (GitHub refused the App's credential; an installation token lasts an hour)"}
	case status == http.StatusForbidden:
		return &surfacev1.NotPermitted{Message: message}
	case status == http.StatusNotFound || status == http.StatusGone:
		return &surfacev1.NotThisAdapters{Message: message}
	case status >= 500:
		return &surfacev1.CouldNotRead{Retryable: true, Message: message}
	default:
		return &surfacev1.CouldNotRead{Message: message}
	}
}

// What GitHub says about a failure is its text, not Panel's: bounded, and
// passed on only for the operator to read.
func hostText(body []byte) string {
	var answer struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &answer) != nil {
		return ""
	}
	text := []rune(strings.TrimSpace(answer.Message))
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
