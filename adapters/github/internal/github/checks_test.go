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

func TestHasCheckRun_FindsOnlyItsOwnAppsAmongEveryRunOnTheHead(t *testing.T) {
	for name, tc := range map[string]struct {
		runs string
		want bool
	}{
		"the App's own":         {`{"app":{"id":7},"external_id":"r1"},{"app":{"id":42},"external_id":"r1"}`, true},
		"another App's":         {`{"app":{"id":7},"external_id":"r1"}`, false},
		"of another review":     {`{"app":{"id":42},"external_id":"r2"}`, false},
		"none, on a quiet head": {``, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := opened(t)
			f.rt.EXPECT().RoundTrip(to(http.MethodGet, "/repos/acme/shop/commits/"+string(head)+"/check-runs")).RunAndReturn(func(r *http.Request) (*http.Response, error) {
				assert.Equal(t, "all", r.URL.Query().Get("filter"), "GitHub lists only the latest of each name unless asked")
				assert.Equal(t, "100", r.URL.Query().Get("per_page"))
				return answer(200, `{"check_runs":[`+tc.runs+`]}`, nil), nil
			}).Once()

			found, err := f.client.HasCheckRun(context.Background(), head, "r1")

			require.NoError(t, err)
			assert.Equal(t, tc.want, found)
		})
	}
}

func TestHasCheckRun_AFailedReadIsNeverNone(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, "/repos/acme/shop/commits/"+string(head)+"/check-runs", 502, ``, nil)

	_, err := f.client.HasCheckRun(context.Background(), head, "r1")

	assert.True(t, surfacev1.Retryable(err))
}

func TestCreateCheckRun_IsCompletedAndNeutralOnItsHead(t *testing.T) {
	f := opened(t)
	var sent map[string]any
	f.rt.EXPECT().RoundTrip(mock.Anything).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		assert.Equal(t, "POST /repos/acme/shop/check-runs", r.Method+" "+r.URL.Path)
		require.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
		return answer(201, `{"id":1}`, nil), nil
	}).Once()

	require.NoError(t, f.client.CreateCheckRun(context.Background(), CheckRun{Head: head, Name: "Panel", Reference: "r1", Title: "Blocked", Summary: "s", Text: "<!-- t -->"}))

	assert.Equal(t, map[string]any{"name": "Panel", "head_sha": string(head), "external_id": "r1", "status": "completed", "conclusion": "neutral",
		"output": map[string]any{"title": "Blocked", "summary": "s", "text": "<!-- t -->"}}, sent)
}
