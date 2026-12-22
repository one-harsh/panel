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
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const (
	api   = "https://api.github.test"
	token = "ghs_installationtokenthatmustneverleak"
	bot   = int64(900)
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
	base, err := url.Parse(api)
	require.NoError(t, err)
	auth := &appAuth{next: rt, api: base, appID: 42}
	auth.key.Store(rsaKey(t))
	return fixture{client: newClient(base, auth, auth), rt: rt}
}

// opened is a client past Open, holding a token for acme/shop that lasts
// another hour, and minting the next from installation 7.
func opened(t *testing.T) fixture {
	return holding(t, time.Now().Add(time.Hour))
}

func holding(t *testing.T, expires time.Time) fixture {
	f := newFixture(t)
	f.client.auth.mint = f.client.minting(7, []byte(`{}`))
	f.client.auth.held = installationToken{value: token, expires: expires}
	f.client.owner, f.client.name, f.client.bot = "acme", "shop", bot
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
