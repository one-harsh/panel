package contract_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/github/internal/adapter"
	"github.com/one-harsh/panel/adapters/github/internal/github"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func TestSession_AnEditedThreadSettlesNothingAndIsToldOnceWhereItsRiskContinues(t *testing.T) {
	const pull = "/repos/acme/shop/pulls/42"
	ctx := context.Background()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	base := NewMockRoundTripper(t)
	on := func(method, path string, times int, respond responder) {
		base.EXPECT().RoundTrip(asking(method, path)).RunAndReturn(respond).Times(times)
	}
	listing := func(listed *[]any) responder {
		return func(r *http.Request) (*http.Response, error) {
			body, err := json.Marshal(*listed)
			require.NoError(t, err)
			return answering(200, string(body))(r)
		}
	}
	bodyOf := func(r *http.Request, sent any) { require.NoError(t, json.NewDecoder(r.Body).Decode(sent)) }

	on(http.MethodGet, "/repos/acme/shop/installation", 1, answering(200, `{"id":7,"app_slug":"panel","permissions":{"pull_requests":"write","contents":"read","checks":"write"}}`))
	on(http.MethodPost, "/app/installations/7/access_tokens", 1, answering(201, `{"token":"ghs_token"}`))
	on(http.MethodGet, "/users/panel[bot]", 1, answering(200, `{"id":900}`))
	on(http.MethodGet, pull, 2, answering(200, `{"state":"open","user":{"id":5},"head":{"sha":"`+string(head)+`"},"base":{"ref":"main"}}`))
	on(http.MethodGet, pull+"/files", 1, answering(200, `[{"filename":"orders.py","patch":"@@ -1 +1,2 @@\n total\n+tax"}]`))

	panel := map[string]any{"id": 900}
	comments := []any{map[string]any{"id": 300, "node_id": "PRRC_300", "user": panel, "pull_request_review_id": 6,
		"body": "Typo in a name.\n\n<!-- panel:risk:r1 -->"}}
	reviews := []any{}
	on(http.MethodGet, pull+"/comments", 5, listing(&comments))
	on(http.MethodGet, pull+"/reviews", 3, listing(&reviews))
	// Someone other than Panel edited the first thread's comment and resolved it.
	base.EXPECT().RoundTrip(asking(http.MethodPost, "/graphql")).RunAndReturn(answering(200, `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[`+
		`{"id":"T1","isResolved":true,"resolvedBy":{"databaseId":12,"login":"jo"},"comments":{"nodes":[{"id":"PRRC_300","lastEditedAt":"2026-12-20T10:00:00Z"}]}},`+
		`{"id":"T2","comments":{"nodes":[{"id":"PRRC_305"}]}}]}}}}}`))
	on(http.MethodPost, pull+"/reviews", 1, func(r *http.Request) (*http.Response, error) {
		var sent struct {
			Body     string
			Comments []struct{ Body string }
		}
		bodyOf(r, &sent)
		require.Len(t, sent.Comments, 1)
		reviews = append(reviews, map[string]any{"id": 7, "user": panel, "state": "COMMENTED", "body": sent.Body, "submitted_at": "2026-12-20T11:00:00Z"})
		comments = append(comments, map[string]any{"id": 305, "node_id": "PRRC_305", "user": panel, "pull_request_review_id": 7,
			"html_url": "https://github.com/acme/shop/pull/42#discussion_r305", "body": sent.Comments[0].Body})
		return answering(200, `{"id":7}`)(r)
	})
	on(http.MethodPost, pull+"/comments/300/replies", 1, answering(502, ``))
	on(http.MethodPost, pull+"/comments/300/replies", 1, func(r *http.Request) (*http.Response, error) {
		var sent struct{ Body string }
		bodyOf(r, &sent)
		assert.Contains(t, sent.Body, "The risk continues [here](https://github.com/acme/shop/pull/42#discussion_r305).")
		comments = append(comments, map[string]any{"id": 306, "in_reply_to_id": 300, "user": panel, "body": sent.Body})
		return answering(201, `{"id":306}`)(r)
	})

	host, err := github.New(base, io.Discard, github.Options{API: "https://api.github.test", AppID: 42, Key: key})
	require.NoError(t, err)
	calling := serving(t, adapter.New(host, io.Discard))
	_, err = calling.Initialize(ctx, asked)
	require.NoError(t, err)

	previous, err := calling.ReadPrevious(ctx)
	require.NoError(t, err)
	assert.Empty(t, previous.Threads, "resolving an edited thread settles nothing")

	id := "r1"
	standing := review
	standing.Findings = []surfacev1.Finding{}
	standing.Risks = []surfacev1.Risk{{ID: &id, Anchor: &anchor, Source: surfacev1.RiskSourceScout, Reason: "Deletes orders"}}
	publishing := surfacev1.PublishParams{Key: "k", Change: change, Review: standing,
		Actions: surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesLeave, Check: surfacev1.ActionsCheckNone}}
	_, err = calling.Publish(ctx, publishing)
	assert.True(t, surfacev1.Retryable(err), "GitHub did not take the reply")
	for range 2 {
		_, err = calling.Publish(ctx, publishing)
		require.NoError(t, err, "a retry posts only the reply, and once")
	}
}
