package github

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const reviewsPath = pullPath + "/reviews"

func TestOwnReviews_AreTheAppsSubmittedOnesByItsIdAlone(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, reviewsPath, 200, `[
		{"id":7,"user":{"id":900,"login":"panel-review[bot]"},"body":"Panel's.","commit_id":"`+string(head)+`","state":"CHANGES_REQUESTED","submitted_at":"2026-12-01T10:00:00Z"},
		{"id":6,"user":{"id":900},"state":"DISMISSED","submitted_at":"2026-12-01T10:00:00Z"},
		{"id":5,"user":{"id":900},"state":"APPROVED","submitted_at":"2026-12-01T10:00:00Z"},
		{"user":{"id":5,"login":"panel-review[bot]"},"body":"Someone else's.","submitted_at":"2026-12-01T10:00:00Z"},
		{"user":{"id":900,"login":"panel-review[bot]"},"body":"Not submitted."}
	]`, nil)

	own, err := f.client.OwnReviews(context.Background(), 42)

	require.NoError(t, err)
	assert.Equal(t, []Review{{ID: 7, Head: head, Body: "Panel's.", RequestsChanges: true}, {ID: 6}, {ID: 5, Approves: true}}, own)
}

func TestOwnReviews_AFailedPageFailsTheRead(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, reviewsPath, 502, ``, nil)

	_, err := f.client.OwnReviews(context.Background(), 42)

	assert.True(t, surfacev1.Retryable(err))
}

func TestReview_IsSubmittedWithItsCommentsInOneRequestBoundToItsHead(t *testing.T) {
	f := opened(t)
	var sent map[string]any
	f.rt.EXPECT().RoundTrip(mock.Anything).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		assert.Equal(t, "POST "+reviewsPath, r.Method+" "+r.URL.Path)
		require.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
		return answer(200, `{"id":7}`, nil), nil
	}).Once()

	id, err := f.client.Review(context.Background(), 42, head, RequestChangesReview, "# Blocked", []LineComment{
		{Path: "orders.py", Lines: Lines{Start: 4, End: 6}, Body: "Drifts."}, {Path: "orders.py", Lines: Lines{Start: 9, End: 9}, Body: "Untested."},
	})

	require.NoError(t, err)
	assert.Equal(t, int64(7), id)
	assert.Equal(t, map[string]any{"commit_id": string(head), "event": "REQUEST_CHANGES", "body": "# Blocked", "comments": []any{
		map[string]any{"path": "orders.py", "body": "Drifts.", "start_line": 4.0, "start_side": "RIGHT", "line": 6.0, "side": "RIGHT"},
		map[string]any{"path": "orders.py", "body": "Untested.", "line": 9.0, "side": "RIGHT"},
	}}, sent)
}

func TestReview_OneGitHubWillNotTakeIsToldApartFromOneThatFailed(t *testing.T) {
	for status, want := range map[int]bool{422: true, 502: false, 403: false} {
		f := opened(t)
		f.on(http.MethodPost, reviewsPath, status, `{"message":"Unprocessable"}`, nil)

		_, err := f.client.Review(context.Background(), 42, head, CommentReview, "# Blocked", nil)

		var refused *Refused
		assert.Equal(t, want, errors.As(err, &refused), status)
	}
}

func TestReview_ARefusalSaysWhichFieldAndWhy(t *testing.T) {
	for answered, want := range map[string]string{
		`{"message":"Validation Failed","errors":[{"field":"pull_request_review_thread.line","message":"could not be resolved"}]}`: "Validation Failed; pull_request_review_thread.line could not be resolved",
		`{"message":"Unprocessable Entity","errors":["Line could not be resolved"]}`:                                               "Unprocessable Entity; Line could not be resolved",
		`{"message":"Validation Failed","errors":[{"code":"custom"},{},"","Line could not be resolved"]}`:                          "422 Unprocessable Entity: Validation Failed; Line could not be resolved",
	} {
		f := opened(t)
		f.on(http.MethodPost, reviewsPath, 422, answered, nil)

		_, err := f.client.Review(context.Background(), 42, head, CommentReview, "# Blocked", nil)

		assert.ErrorContains(t, err, want)
	}
}

func TestDismiss_IsAskedForOneReviewWithTheMessage(t *testing.T) {
	f := opened(t)
	f.rt.EXPECT().RoundTrip(to(http.MethodPut, reviewsPath+"/7/dismissals")).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		sent, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		assert.JSONEq(t, `{"message":"No longer."}`, string(sent))
		return answer(200, `{}`, nil), nil
	}).Once()

	require.NoError(t, f.client.Dismiss(context.Background(), 42, 7, "No longer."))
}

func TestEditReview_ReplacesTheTextOfOneReview(t *testing.T) {
	f := opened(t)
	f.rt.EXPECT().RoundTrip(to(http.MethodPut, reviewsPath+"/7")).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		sent, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		assert.JSONEq(t, `{"body":"Fine."}`, string(sent))
		return answer(200, `{}`, nil), nil
	}).Once()

	require.NoError(t, f.client.EditReview(context.Background(), 42, 7, "Fine."))
}

func TestOwnThreads_AreTheAppsAloneNamedByTheirFirstComments(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, pullPath+"/comments", 200, `[
		{"id":1,"node_id":"PRRC_1","html_url":"https://github.com/acme/shop/pull/42#discussion_r1","user":{"id":900},"body":"Drifts.","pull_request_review_id":7},
		{"id":2,"node_id":"PRRC_2","user":{"id":900},"body":"Fixed.","in_reply_to_id":1},
		{"id":4,"node_id":"PRRC_4","user":{"id":5,"login":"jo"},"body":"Thanks.","in_reply_to_id":1},
		{"id":5,"node_id":"PRRC_5","user":null,"body":"Gone.","in_reply_to_id":1},
		{"id":3,"node_id":"PRRC_3","user":{"id":5},"body":"Drifts."},
		{"id":6,"node_id":"PRRC_6","user":{"id":900},"body":"Changed by jo.","pull_request_review_id":7}
	]`, nil)
	f.on(http.MethodPost, "/graphql", 200, `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[
		{"id":"PRRT_1","comments":{"nodes":[{"id":"PRRC_1","lastEditedAt":null}]}},
		{"id":"PRRT_6","comments":{"nodes":[{"id":"PRRC_6","lastEditedAt":"2026-12-20T10:00:00Z"}]}}]}}}}}`, nil)

	threads, err := f.client.OwnThreads(context.Background(), 42)

	require.NoError(t, err)
	assert.Equal(t, []Thread{{ID: "PRRC_1", Comment: 1, Replies: []string{"Fixed."}, Answers: []Answer{{ID: "PRRC_4", By: Account{ID: 5, Login: "jo"}, Body: "Thanks."}, {ID: "PRRC_5", Body: "Gone."}}, URL: "https://github.com/acme/shop/pull/42#discussion_r1", Body: "Drifts.", Review: 7},
		{ID: "PRRC_6", Comment: 6, Body: "Changed by jo.", Review: 7, Edited: true}}, threads)
}

func TestOwnThreads_AreAnErrorWhenGitHubDoesNotSayWhichWereEdited(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, pullPath+"/comments", 200, `[{"id":1,"node_id":"PRRC_1","user":{"id":900},"body":"Drifts."}]`, nil)
	f.on(http.MethodPost, "/graphql", 502, ``, nil)

	_, err := f.client.OwnThreads(context.Background(), 42)

	assert.ErrorAs(t, err, new(*surfacev1.CouldNotRead))
}
