package contract_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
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
// whichever calls succeed or fail after it is minted, neither reaches the
// adapter's log or an answer Panel reads.
func TestSecret_TheTokenAndTheJWTNeverReachTheLogOrAnAnswer(t *testing.T) {
	const token = "ghs_installationtokenthatmustneverleak"
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	base := NewMockRoundTripper(t)
	var signed string
	base.EXPECT().RoundTrip(asking(http.MethodGet, "/repos/acme/shop/installation")).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		signed = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		return answering(200, `{"id":7,"app_slug":"panel","permissions":{"pull_requests":"write","contents":"read","issues":"read","checks":"write","statuses":"read"}}`)(r)
	}).Once()
	base.EXPECT().RoundTrip(asking(http.MethodPost, "/app/installations/7/access_tokens")).RunAndReturn(answering(201, `{"token":"`+token+`"}`)).Once()
	for _, call := range []struct {
		method, path, body string
		times              int
	}{
		{http.MethodGet, "/users/panel[bot]", `{"id":900}`, 1},
		{http.MethodGet, "/repos/acme/shop/pulls/42", `{"state":"open","head":{"sha":"` + string(head) + `"},"base":{"ref":"main"}}`, 3},
		{http.MethodGet, "/repos/acme/shop/compare/refs/heads/main..." + string(head), `{"merge_base_commit":{"sha":"` + string(mergeBase) + `"}}`, 1},
		{http.MethodGet, "/repos/acme/shop/issues/42/comments", `[]`, 1},
		{http.MethodGet, "/repos/acme/shop/pulls/42/comments", `[]`, 1},
		{http.MethodGet, "/repos/acme/shop/pulls/42/reviews", `[]`, 4},
		{http.MethodGet, "/repos/acme/shop/pulls/42/files", `[{"filename":"orders.py","patch":"@@ -1,9 +1,9 @@"}]`, 2},
		{http.MethodGet, "/repos/acme/shop/pulls/42/reviews/1/comments", `[]`, 1},
		{http.MethodPost, "/graphql", `{"data":{"repository":{"pullRequest":{"closingIssuesReferences":{}}}}}`, 1},
		{http.MethodGet, "/repos/acme/shop/commits/" + string(head) + "/check-runs", `{}`, 1},
		{http.MethodGet, "/repos/acme/shop/commits/" + string(head) + "/status", `{}`, 1},
		{http.MethodPost, "/repos/acme/shop/check-runs", `{}`, 1},
	} {
		base.EXPECT().RoundTrip(asking(call.method, call.path)).RunAndReturn(func(r *http.Request) (*http.Response, error) {
			assert.Equal(t, "Bearer "+token, r.Header.Get("Authorization"), call.path)
			return answering(200, call.body)(r)
		}).Times(call.times)
	}
	base.EXPECT().RoundTrip(asking(http.MethodPost, "/repos/acme/shop/pulls/42/reviews")).RunAndReturn(answering(502, `{"message":"Server Error"}`)).Once()
	base.EXPECT().RoundTrip(asking(http.MethodPost, "/repos/acme/shop/pulls/42/reviews")).RunAndReturn(answering(422, `{"message":"Validation Failed","errors":["Line could not be resolved"]}`)).Once()
	base.EXPECT().RoundTrip(asking(http.MethodPost, "/repos/acme/shop/pulls/42/reviews")).RunAndReturn(answering(200, `{"id":1}`)).Once()
	base.EXPECT().RoundTrip(mock.Anything).Return(nil, errors.New("connection reset by peer")).Twice()
	var log strings.Builder
	host, err := github.New(base, &log, github.Options{API: "https://api.github.test", AppID: 42, Key: key})
	require.NoError(t, err)
	calling := serving(t, adapter.New(host, &log))
	ctx := context.Background()
	publish := surfacev1.PublishParams{Key: "k", Change: change, Review: review, Record: &record,
		Actions: surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesLeave, Check: surfacev1.ActionsCheckNone}}

	initialized, err := calling.Initialize(ctx, asked)
	require.NoError(t, err)
	read, err := calling.ReadChange(ctx)
	require.NoError(t, err)
	_, unread := calling.StillStands(ctx, surfacev1.StillStandsParams{Change: change})
	require.ErrorContains(t, unread, "connection reset by peer")
	_, unpublished := calling.Publish(ctx, publish)
	require.ErrorContains(t, unpublished, "502")
	published, err := calling.Publish(ctx, publish)
	require.NoError(t, err)
	kept, err := calling.ReadRecord(ctx)
	require.NoError(t, err)
	unrevoked := host.Revoke(ctx)
	require.ErrorContains(t, unrevoked, "connection reset by peer")

	answered, err := json.Marshal([]any{initialized, read, published, kept, unread.Error(), unpublished.Error(), unrevoked.Error()})
	require.NoError(t, err)
	require.NotEmpty(t, signed)
	assert.Contains(t, log.String(), "panel-github: POST api.github.test/app/installations/7/access_tokens: 201 Created")
	assert.Contains(t, log.String(), "panel-github: GitHub refused the review, so it is posted again with no finding on its lines: ")
	assert.Contains(t, log.String(), "check-runs: 200 OK")
	for _, written := range []string{string(answered), log.String()} {
		assert.NotContains(t, written, token)
		assert.NotContains(t, written, signed)
	}
}
