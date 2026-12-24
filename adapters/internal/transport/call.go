package transport

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const (
	MaxBody = 64 << 20

	requestTimeout = 30 * time.Second
	maxRedirects   = 10
	hostTextCap    = 200
)

func SameOrigin(a, b *url.URL) bool { return a.Scheme == b.Scheme && a.Host == b.Host }

func NewClient(api *url.URL, layered http.RoundTripper) *http.Client {
	return &http.Client{Transport: layered, Timeout: requestTimeout, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		// A redirect elsewhere is answered as it came, never followed with
		// the host's credential.
		if !SameOrigin(next.URL, api) {
			return http.ErrUseLastResponse
		}
		if len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		return nil
	}}
}

func Resolve(api *url.URL, path string, query url.Values) (*url.URL, error) {
	target, err := url.Parse(api.String() + path)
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

type Answer struct {
	Status int
	Header http.Header
	Body   []byte
}

func (a Answer) Succeeded() bool { return a.Status >= 200 && a.Status < 300 }

// The host's answer whatever its status, since what a status means is each
// host's own; an error is a request that got none, or one too long to take.
func Do(client *http.Client, req *http.Request) (Answer, error) {
	asked := req.Method + " " + req.URL.Path
	resp, err := client.Do(req)
	if err != nil {
		return Answer{}, unanswered(asked, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody+1))
	if err != nil {
		return Answer{}, &surfacev1.CouldNotRead{Retryable: true, Message: fmt.Sprintf("%s: reading the answer: %v", asked, err)}
	}
	if len(body) > MaxBody {
		return Answer{}, &surfacev1.CouldNotRead{Message: fmt.Sprintf("%s: the answer is over %d bytes", asked, MaxBody)}
	}
	return Answer{Status: resp.StatusCode, Header: resp.Header, Body: body}, nil
}

func unanswered(asked string, err error) error {
	// A layer that makes the credential fails with the protocol's own answer.
	var answered surfacev1.WireError
	if errors.As(err, &answered) {
		return answered
	}
	var failed *url.Error
	if errors.As(err, &failed) {
		err = failed.Err
	}
	return &surfacev1.CouldNotRead{Retryable: true, Message: fmt.Sprintf("%s: %v", asked, err)}
}

// What a host says about a failure is its text, not Panel's: bounded, and
// passed on only for the operator to read.
func Bounded(said string) string {
	text := []rune(strings.TrimSpace(said))
	if len(text) > hostTextCap {
		return string(text[:hostTextCap]) + "…"
	}
	return string(text)
}
