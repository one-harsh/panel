package github

import (
	"crypto/rand"
	"crypto/rsa"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const (
	api   = "https://api.github.test"
	token = "ghs_installationtokenthatmustneverleak"
)

var generated = sync.OnceValues(func() (*rsa.PrivateKey, error) { return rsa.GenerateKey(rand.Reader, 2048) })

func rsaKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := generated()
	require.NoError(t, err)
	return key
}

// The client's own code over a mocked network: its App credential is
// applied, and the shared request log New puts around it is tested in its
// own package.
type fixture struct {
	client *Client
	rt     *MockRoundTripper
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	rt := NewMockRoundTripper(t)
	auth := &appAuth{next: rt, appID: 42, key: rsaKey(t)}
	base, err := url.Parse(api)
	require.NoError(t, err)
	return fixture{client: newClient(base, &http.Client{Transport: auth}, auth), rt: rt}
}

// opened is a client past Open, holding a token for acme/shop.
func opened(t *testing.T) fixture {
	f := newFixture(t)
	f.client.auth.hold(token)
	f.client.owner, f.client.name = "acme", "shop"
	return f
}

func answer(status int, body string, header http.Header) *http.Response {
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body))}
}

type responder func(*http.Request) (*http.Response, error)

func replying(status int, body string, header http.Header) responder {
	return func(*http.Request) (*http.Response, error) { return answer(status, body, header), nil }
}

func to(method, path string) any {
	return mock.MatchedBy(func(r *http.Request) bool { return r.Method == method && r.URL.Path == path })
}

func (f fixture) on(method, path string, status int, body string, header http.Header) {
	f.rt.EXPECT().RoundTrip(to(method, path)).RunAndReturn(replying(status, body, header)).Once()
}
