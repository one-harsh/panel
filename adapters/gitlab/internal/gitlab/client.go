package gitlab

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

	"github.com/one-harsh/panel/adapters/internal/transport"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

type Options struct {
	// The instance, such as https://gitlab.example.com. It may have a path.
	BaseURL string
	Token   string
}

type Client struct {
	api  *url.URL
	http *http.Client
}

func ParseInstance(text string) (*url.URL, error) {
	instance, err := url.Parse(text)
	// Every request carries the token, so only https is allowed. The error does
	// not quote the URL, which can hold a credential.
	if err != nil || instance.Scheme != "https" || instance.Host == "" || instance.User != nil || instance.RawQuery != "" || instance.Fragment != "" {
		return nil, errors.New("it is not an https URL with only a host and a path, such as https://gitlab.example.com")
	}
	if strings.HasSuffix(strings.TrimSuffix(instance.Path, "/"), "/api/v4") {
		return nil, errors.New("it names the instance's API, and the instance itself is needed, such as https://gitlab.example.com")
	}
	return instance, nil
}

func New(base http.RoundTripper, log io.Writer, options Options) (*Client, error) {
	instance, err := ParseInstance(options.BaseURL)
	if err != nil {
		return nil, err
	}
	api := instance.JoinPath("api", "v4")
	auth := tokenAuth{next: base, api: api, token: options.Token}
	return &Client{api: api, http: transport.NewClient(api, transport.RequestLog(auth, log, "panel-gitlab"))}, nil
}

type tokenAuth struct {
	next  http.RoundTripper
	api   *url.URL
	token string
}

// The token is set here, not on the request: when Go's client follows a
// redirect to another host, it drops Authorization but keeps this header.
func (a tokenAuth) RoundTrip(req *http.Request) (*http.Response, error) {
	if !transport.SameOrigin(req.URL, a.api) {
		return a.next.RoundTrip(req)
	}
	signed := req.Clone(req.Context())
	signed.Header.Set("PRIVATE-TOKEN", a.token)
	return a.next.RoundTrip(signed)
}

func (c *Client) get(ctx context.Context, path string, query url.Values, into any) error {
	target, err := transport.Resolve(c.api, path, query)
	if err != nil {
		return err
	}
	_, err = c.ask(ctx, target, into)
	return err
}

// With nothing to send or to read, sent or into is nil.
func (c *Client) write(ctx context.Context, method, path string, sent, into any) error {
	target, err := transport.Resolve(c.api, path, nil)
	if err != nil {
		return err
	}
	return c.sendJSON(ctx, method, target, sent, into)
}

func (c *Client) sendJSON(ctx context.Context, method string, target *url.URL, sent, into any) error {
	var body io.Reader = http.NoBody
	if sent != nil {
		text, err := json.Marshal(sent)
		if err != nil {
			return err
		}
		body = bytes.NewReader(text)
	}
	_, err := c.send(ctx, method, target, body, into)
	return err
}

func (c *Client) ask(ctx context.Context, target *url.URL, into any) (http.Header, error) {
	return c.send(ctx, http.MethodGet, target, http.NoBody, into)
}

func (c *Client) send(ctx context.Context, method string, target *url.URL, body io.Reader, into any) (http.Header, error) {
	asked := method + " " + target.Path
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, &surfacev1.CouldNotRead{Message: fmt.Sprintf("%s: %v", asked, err)}
	}
	if body != http.NoBody {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "panel-gitlab")
	answer, err := transport.Do(c.http, req)
	if err != nil {
		return nil, err
	}
	if !answer.Succeeded() {
		return nil, failure(asked, answer)
	}
	if into == nil {
		return answer.Header, nil
	}
	if err := json.Unmarshal(answer.Body, into); err != nil {
		return nil, &surfacev1.CouldNotRead{Message: fmt.Sprintf("%s: GitLab's answer could not be read: %v", asked, err)}
	}
	return answer.Header, nil
}

// Every item of a list, whatever number of pages GitLab gives it in.
func list[T any](ctx context.Context, c *Client, path string) ([]T, error) {
	first, err := transport.Resolve(c.api, path, url.Values{"per_page": {"100"}})
	if err != nil {
		return nil, err
	}
	var items []T
	err = transport.Pages(first, func(page *url.URL) (http.Header, error) {
		var some []T
		header, err := c.ask(ctx, page, &some)
		items = append(items, some...)
		return header, err
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

// https://docs.gitlab.com/api/rest/troubleshooting/#status-codes
func failure(asked string, answer transport.Answer) error {
	message := fmt.Sprintf("%s: %d %s", asked, answer.Status, http.StatusText(answer.Status))
	if text := hostText(answer.Body); text != "" {
		message += ": " + text
	}
	switch {
	// Panel does the retrying, so a rate limit is not waited out here.
	case answer.Status == http.StatusTooManyRequests:
		return &surfacev1.CouldNotRead{Retryable: true, Message: message + " (GitLab's rate limit)"}
	case answer.Status == http.StatusUnauthorized:
		return &surfacev1.NotPermitted{Message: message + " (the token is unknown, expired or revoked, or its user may not ask this)"}
	case answer.Status == http.StatusForbidden:
		return &surfacev1.NotPermitted{Message: message}
	case answer.Status == http.StatusNotFound:
		return &surfacev1.NotThisAdapters{Message: message + " (it is not there, or the token's user may not see it: GitLab answers both alike)"}
	case answer.Status >= 500:
		return &surfacev1.CouldNotRead{Retryable: true, Message: message}
	default:
		return &surfacev1.CouldNotRead{Message: message}
	}
}

// GitLab gives the reason in message. For a token that lacks a scope, it uses
// OAuth's fields instead and lists the scopes needed.
// https://docs.gitlab.com/api/rest/authentication/
func hostText(body []byte) string {
	var answer struct {
		Message     json.RawMessage `json:"message"`
		Error       string          `json:"error"`
		Description string          `json:"error_description"`
		Scope       string          `json:"scope"`
	}
	if json.Unmarshal(body, &answer) != nil {
		return ""
	}
	var said string
	if json.Unmarshal(answer.Message, &said) != nil {
		said = string(answer.Message)
	}
	for _, more := range []string{answer.Error, answer.Description, answer.Scope} {
		if more != "" {
			said = strings.TrimPrefix(said+"; "+more, "; ")
		}
	}
	return transport.Bounded(said)
}
