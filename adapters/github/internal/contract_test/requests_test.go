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

// A first review approves or requests changes. The next one, which needs a
// person, is a comment and withdraws that; when that fails, trying again
// withdraws it without posting the review twice.
func TestSession_WhatAReviewDidIsWithdrawnByTheNextOneThatNeedsAPerson(t *testing.T) {
	for event, first := range map[string]struct {
		outcome surfacev1.Outcome
		actions surfacev1.Actions
	}{
		"APPROVE":         {surfacev1.OutcomeApprovableClean, surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesWithdraw, Approve: true, Check: surfacev1.ActionsCheckNone}},
		"REQUEST_CHANGES": {surfacev1.OutcomeBlocked, surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesSet, Check: surfacev1.ActionsCheckNone}},
	} {
		t.Run(event, func(t *testing.T) { withdrawnByTheNext(t, event, first.outcome, first.actions) })
	}
}

func withdrawnByTheNext(t *testing.T, event string, outcome surfacev1.Outcome, actions surfacev1.Actions) {
	const pull = "/repos/acme/shop/pulls/42"
	ctx := context.Background()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	base := NewMockRoundTripper(t)
	on := func(method, path string, times int, respond responder) {
		base.EXPECT().RoundTrip(asking(method, path)).RunAndReturn(respond).Times(times)
	}
	on(http.MethodGet, "/repos/acme/shop/installation", 1, answering(200, `{"id":7,"app_slug":"panel","permissions":{"pull_requests":"write","contents":"write"}}`))
	on(http.MethodPost, "/app/installations/7/access_tokens", 1, answering(201, `{"token":"ghs_token"}`))
	on(http.MethodGet, "/users/panel[bot]", 1, answering(200, `{"id":900}`))
	on(http.MethodGet, pull, 1, answering(200, `{"state":"open","user":{"id":5},"head":{"sha":"`+string(head)+`"},"base":{"ref":"main"}}`))
	on(http.MethodGet, "/repos/acme/shop/rules/branches/main", 1, answering(200, `[{"type":"pull_request","parameters":{"required_approving_review_count":1}}]`))
	on(http.MethodPost, "/graphql", 1, answering(200, `{"data":{"repository":{"pullRequest":{"baseRef":{"refUpdateRule":null}}}}}`))
	on(http.MethodGet, pull+"/comments", 5, answering(200, `[]`))
	on(http.MethodGet, pull+"/files", 2, answering(200, `[]`))

	// A person's own request stands beside Panel's throughout.
	reviews := []map[string]any{{"id": 3, "user": map[string]any{"id": 5}, "state": "CHANGES_REQUESTED", "submitted_at": "2026-12-01T10:00:00Z"}}
	on(http.MethodGet, pull+"/reviews", 3, func(r *http.Request) (*http.Response, error) {
		listed, err := json.Marshal(reviews)
		require.NoError(t, err)
		return answering(200, string(listed))(r)
	})
	var events []string
	on(http.MethodPost, pull+"/reviews", 2, func(r *http.Request) (*http.Response, error) {
		var sent struct{ Event, Body string }
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &sent))
		events = append(events, sent.Event)
		state := map[string]string{"APPROVE": "APPROVED", "REQUEST_CHANGES": "CHANGES_REQUESTED", "COMMENT": "COMMENTED"}[sent.Event]
		reviews = append(reviews, map[string]any{"id": 6 + len(events), "user": map[string]any{"id": 900}, "state": state, "body": sent.Body, "submitted_at": "2026-12-01T11:00:00Z"})
		return answering(200, `{"id":7}`)(r)
	})
	on(http.MethodPut, pull+"/reviews/7/dismissals", 1, answering(502, ``))
	on(http.MethodPut, pull+"/reviews/7/dismissals", 1, answering(200, `{}`))

	host, err := github.New(base, io.Discard, github.Options{API: "https://api.github.test", AppID: 42, Key: key})
	require.NoError(t, err)
	calling := serving(t, adapter.New(host, io.Discard))
	initialized, err := calling.Initialize(ctx, asked)
	require.NoError(t, err)
	require.NotNil(t, initialized.Capabilities.Actions)
	assert.True(t, *initialized.Capabilities.Actions.Approve)
	assert.True(t, *initialized.Capabilities.Actions.RequestChanges)

	first := surfacev1.PublishParams{Key: "first", Change: change, Review: review, Actions: actions}
	first.Review.Verdict = surfacev1.Verdict{Outcome: outcome, Holds: []surfacev1.Outcome{outcome}}
	first.Review.Findings = []surfacev1.Finding{}
	_, err = calling.Publish(ctx, first)
	require.NoError(t, err)

	next := surfacev1.PublishParams{Key: "second", Change: change, Review: review,
		Actions: surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesWithdraw, Check: surfacev1.ActionsCheckNone}}
	next.Review.Verdict = surfacev1.Verdict{Outcome: surfacev1.OutcomeNeedsAPerson, Holds: []surfacev1.Outcome{surfacev1.OutcomeNeedsAPerson}}
	next.Review.Findings = []surfacev1.Finding{}
	_, err = calling.Publish(ctx, next)
	var failed *surfacev1.CouldNotPublish
	require.ErrorAs(t, err, &failed)
	assert.True(t, failed.Published)
	assert.True(t, failed.Retryable)
	assert.Contains(t, failed.Message, "dismissing Panel's earlier reviews: ")

	_, err = calling.Publish(ctx, next)
	require.NoError(t, err)
	assert.Equal(t, []string{event, "COMMENT"}, events)
}
