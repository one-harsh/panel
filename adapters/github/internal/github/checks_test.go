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

func TestOwnCheckRuns_AreTheAppsByItsIdAloneAmongEveryRunOnTheHead(t *testing.T) {
	const panels = `"name":"Panel","external_id":"r1","output":{"title":"Blocked","summary":"s","text":"t"}`
	for name, tc := range map[string]struct {
		runs string
		want []CheckRun
	}{
		"the App's own": {`{"app":{"id":7},` + panels + `},{"app":{"id":42},` + panels + `},{"app":{"id":42},"external_id":"r2","output":{"summary":"s2","text":null}}`,
			[]CheckRun{{Head: head, Reference: "r1", Summary: "s", Text: "t"}, {Head: head, Reference: "r2", Summary: "s2"}}},
		"another App's, saying it is Panel's": {`{"app":{"id":7},` + panels + `}`, nil},
		"none, on a quiet head":               {``, nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := opened(t)
			f.rt.EXPECT().RoundTrip(to(http.MethodGet, "/repos/acme/shop/commits/"+string(head)+"/check-runs")).RunAndReturn(func(r *http.Request) (*http.Response, error) {
				assert.Equal(t, "all", r.URL.Query().Get("filter"), "GitHub lists only the latest of each name unless asked")
				assert.Equal(t, "100", r.URL.Query().Get("per_page"))
				return answer(200, `{"check_runs":[`+tc.runs+`]}`, nil), nil
			}).Once()

			own, err := f.client.OwnCheckRuns(context.Background(), head)

			require.NoError(t, err)
			assert.Equal(t, tc.want, own)
		})
	}
}

func TestOwnCheckRuns_AFailedReadIsNeverNone(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, "/repos/acme/shop/commits/"+string(head)+"/check-runs", 502, ``, nil)

	_, err := f.client.OwnCheckRuns(context.Background(), head)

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

	require.NoError(t, f.client.CreateCheckRun(context.Background(), CheckRun{Head: head, Name: "Panel", Reference: "r1", Conclusion: "failure", Title: "Blocked", Summary: "s", Text: "<!-- t -->"}))

	assert.Equal(t, map[string]any{"name": "Panel", "head_sha": string(head), "external_id": "r1", "status": "completed", "conclusion": "failure",
		"output": map[string]any{"title": "Blocked", "summary": "s", "text": "<!-- t -->"}}, sent)
}
