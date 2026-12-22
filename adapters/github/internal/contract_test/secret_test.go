package contract_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/github/internal/adapter"
	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
	"github.com/one-harsh/panel/protocol/surface/v1/client"
	"github.com/one-harsh/panel/protocol/surface/v1/server"
)

func serving(t *testing.T, a server.Adapter) *client.Client {
	t.Helper()
	toAdapter, fromPanel := io.Pipe()
	toPanel, fromAdapter := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- server.Serve(context.Background(), toAdapter, fromAdapter, a)
		_ = fromAdapter.Close()
	}()
	calling, err := client.New(jsonrpc.NewStream(toPanel, fromPanel), client.Options{Timeout: 10 * time.Second})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, calling.Close(context.Background()))
		select {
		case err := <-done:
			assert.NoError(t, err)
		case <-time.After(10 * time.Second):
			assert.Fail(t, "the adapter did not end once its input closed")
		}
	})
	return calling
}

type responder func(*http.Request) (*http.Response, error)

func answering(status int, body string) responder {
	return func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
}

func asking(method, path string) any {
	return mock.MatchedBy(func(r *http.Request) bool { return r.Method == method && r.URL.Path == path })
}

// The token the App is handed, and the JWT it signs, go to GitHub alone:
// however calls fail after it is minted, neither reaches the adapter's log or
// an answer Panel reads.
func TestSecret_TheTokenAndTheJWTNeverReachTheLogOrAnAnswer(t *testing.T) {
	const token = "ghs_installationtokenthatmustneverleak"
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	base := NewMockRoundTripper(t)
	var signed string
	base.EXPECT().RoundTrip(asking(http.MethodGet, "/repos/acme/shop/installation")).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		signed = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		return answering(200, `{"id":7,"app_slug":"panel","permissions":{"pull_requests":"read","contents":"read"}}`)(r)
	}).Once()
	base.EXPECT().RoundTrip(asking(http.MethodPost, "/app/installations/7/access_tokens")).RunAndReturn(answering(201, `{"token":"`+token+`"}`)).Once()
	base.EXPECT().RoundTrip(asking(http.MethodGet, "/users/panel[bot]")).RunAndReturn(answering(200, `{"id":900}`)).Once()
	base.EXPECT().RoundTrip(asking(http.MethodGet, "/repos/acme/shop/pulls/42")).RunAndReturn(answering(200, `{"state":"open","head":{"sha":"9f2c"},"base":{"ref":"main"}}`)).Once()
	base.EXPECT().RoundTrip(mock.Anything).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/compare/main...9f2c") {
			return answering(502, `{"message":"Server Error"}`)(r)
		}
		return nil, errors.New("connection reset by peer")
	}).Maybe()
	var log strings.Builder
	host, err := github.New(base, &log, github.Options{API: "https://api.github.test", AppID: 42, Key: key})
	require.NoError(t, err)
	calling := serving(t, adapter.New(host, io.Discard))
	ctx := context.Background()

	var answers []string
	_, err = calling.Initialize(ctx, surfacev1.InitializeParams{Versions: []surfacev1.Version{surfacev1.Version1}, Repository: "acme/shop", Change: "42"})
	require.NoError(t, err)
	_, err = calling.ReadChange(ctx)
	require.Error(t, err)
	answers = append(answers, err.Error())
	_, err = calling.StillStands(ctx, surfacev1.StillStandsParams{Change: surfacev1.Change{Repository: "acme/shop", Head: "9f2c", Target: "main", MergeBase: "41ab"}})
	require.Error(t, err)
	answers = append(answers, err.Error())
	err = host.Revoke(ctx)
	require.Error(t, err)
	answers = append(answers, err.Error())

	require.NotEmpty(t, signed)
	assert.Contains(t, log.String(), "panel-github: POST api.github.test/app/installations/7/access_tokens: 201 Created")
	for _, written := range append(answers, log.String()) {
		assert.NotContains(t, written, token)
		assert.NotContains(t, written, signed)
	}
}
