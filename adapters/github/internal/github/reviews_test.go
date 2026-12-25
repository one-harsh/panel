package github

import (
	"context"
	"encoding/json"
	"errors"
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
		{"id":7,"user":{"id":900,"login":"panel-review[bot]"},"body":"Panel's.","commit_id":"`+string(head)+`","submitted_at":"2026-12-01T10:00:00Z"},
		{"user":{"id":5,"login":"panel-review[bot]"},"body":"Someone else's.","submitted_at":"2026-12-01T10:00:00Z"},
		{"user":{"id":900,"login":"panel-review[bot]"},"body":"Not submitted."}
	]`, nil)

	own, err := f.client.OwnReviews(context.Background(), 42)

	require.NoError(t, err)
	assert.Equal(t, []Review{{ID: 7, Head: head, Body: "Panel's."}}, own)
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

	id, err := f.client.Review(context.Background(), 42, head, "# Blocked", []LineComment{
		{Path: "orders.py", Lines: Lines{Start: 4, End: 6}, Body: "Drifts."}, {Path: "orders.py", Lines: Lines{Start: 9, End: 9}, Body: "Untested."},
	})

	require.NoError(t, err)
	assert.Equal(t, int64(7), id)
	assert.Equal(t, map[string]any{"commit_id": string(head), "event": "COMMENT", "body": "# Blocked", "comments": []any{
		map[string]any{"path": "orders.py", "body": "Drifts.", "start_line": 4.0, "start_side": "RIGHT", "line": 6.0, "side": "RIGHT"},
		map[string]any{"path": "orders.py", "body": "Untested.", "line": 9.0, "side": "RIGHT"},
	}}, sent)
}

func TestReview_OneGitHubWillNotTakeIsToldApartFromOneThatFailed(t *testing.T) {
	for status, want := range map[int]bool{422: true, 502: false, 403: false} {
		f := opened(t)
		f.on(http.MethodPost, reviewsPath, status, `{"message":"Unprocessable"}`, nil)

		_, err := f.client.Review(context.Background(), 42, head, "# Blocked", nil)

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

		_, err := f.client.Review(context.Background(), 42, head, "# Blocked", nil)

		assert.ErrorContains(t, err, want)
	}
}

func TestOwnThreads_AreTheAppsAloneNamedByTheirFirstComments(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, pullPath+"/comments", 200, `[
		{"id":1,"node_id":"PRRC_1","html_url":"https://github.com/acme/shop/pull/42#discussion_r1","user":{"id":900},"body":"Drifts."},
		{"id":2,"node_id":"PRRC_2","user":{"id":900},"body":"Fixed.","in_reply_to_id":1},
		{"id":4,"node_id":"PRRC_4","user":{"id":5,"login":"jo"},"body":"Thanks.","in_reply_to_id":1},
		{"id":5,"node_id":"PRRC_5","user":null,"body":"Gone.","in_reply_to_id":1},
		{"id":3,"node_id":"PRRC_3","user":{"id":5},"body":"Drifts."}
	]`, nil)

	threads, err := f.client.OwnThreads(context.Background(), 42)

	require.NoError(t, err)
	assert.Equal(t, []Thread{{ID: "PRRC_1", Comment: 1, Replies: []string{"Fixed."}, Answers: []Answer{{By: Account{ID: 5, Login: "jo"}, Body: "Thanks."}, {Body: "Gone."}}, URL: "https://github.com/acme/shop/pull/42#discussion_r1", Body: "Drifts."}}, threads)
}
