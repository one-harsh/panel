package gitlab

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const (
	instance = "https://gitlab.example.test"
	token    = "glpat-atokenthatmustneverleak"
)

func reaching(t *testing.T) (*Client, *MockRoundTripper) {
	t.Helper()
	rt := NewMockRoundTripper(t)
	client, err := New(rt, io.Discard, Options{BaseURL: instance, Token: token})
	require.NoError(t, err)
	return client, rt
}

type responder func(*http.Request) (*http.Response, error)

func replying(status int, body string, header http.Header) responder {
	return func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
}

// Compares the escaped URL: GitLab answers 404 when a / in a project's path is
// not escaped.
func asking(target string) any {
	return mock.MatchedBy(func(r *http.Request) bool {
		return r.Method == http.MethodGet && r.URL.String() == target && r.Header.Get("PRIVATE-TOKEN") == token
	})
}
