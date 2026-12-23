package github

import (
	"context"
	"encoding/json"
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
		{"user":{"id":900,"login":"panel-review[bot]"},"body":"Panel's.","submitted_at":"2026-12-01T10:00:00Z"},
		{"user":{"id":5,"login":"panel-review[bot]"},"body":"Someone else's.","submitted_at":"2026-12-01T10:00:00Z"},
		{"user":{"id":900,"login":"panel-review[bot]"},"body":"Not submitted."}
	]`, nil)

	bodies, err := f.client.OwnReviews(context.Background(), 42)

	require.NoError(t, err)
	assert.Equal(t, []string{"Panel's."}, bodies)
}

func TestOwnReviews_AFailedPageFailsTheRead(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, reviewsPath, 502, ``, nil)

	_, err := f.client.OwnReviews(context.Background(), 42)

	assert.True(t, surfacev1.Retryable(err))
}

func TestReview_IsSubmittedInOneRequestBoundToItsHead(t *testing.T) {
	f := opened(t)
	var sent map[string]string
	f.rt.EXPECT().RoundTrip(mock.Anything).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		assert.Equal(t, "POST "+reviewsPath, r.Method+" "+r.URL.Path)
		require.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
		return answer(200, `{"id":1}`, nil), nil
	}).Once()

	require.NoError(t, f.client.Review(context.Background(), 42, head, "# Approvable"))

	assert.Equal(t, map[string]string{"commit_id": string(head), "event": "COMMENT", "body": "# Approvable"}, sent)
}
