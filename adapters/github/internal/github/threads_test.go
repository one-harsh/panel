package github

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

var drifts = Thread{ID: "PRRC_1", Comment: 1}

func asks(t *testing.T, f fixture, answers ...string) *[]map[string]any {
	t.Helper()
	var sent []map[string]any
	for _, answered := range answers {
		f.rt.EXPECT().RoundTrip(mock.Anything).RunAndReturn(func(r *http.Request) (*http.Response, error) {
			assert.Equal(t, http.MethodPost, r.Method)
			var body map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			body["path"] = r.URL.Path
			sent = append(sent, body)
			return answer(200, answered, nil), nil
		}).Once()
	}
	return &sent
}

func TestReply_GoesToTheThreadsFirstComment(t *testing.T) {
	f := opened(t)
	sent := asks(t, f, `{"id":9}`)

	require.NoError(t, f.client.Reply(context.Background(), 42, drifts, "Fixed."))

	assert.Equal(t, []map[string]any{{"path": pullPath + "/comments/1/replies", "body": "Fixed."}}, *sent)
}

func TestCollapse_FoldsTheCommentAsResolved(t *testing.T) {
	f := opened(t)
	sent := asks(t, f, `{"data":{"minimizeComment":{}}}`)

	require.NoError(t, f.client.Collapse(context.Background(), drifts))

	assert.Contains(t, (*sent)[0]["query"], "classifier:RESOLVED")
	assert.Equal(t, map[string]any{"comment": "PRRC_1"}, (*sent)[0]["variables"])
}

func threadsPage(resolved, more string) string {
	return `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"id":"PRRT_1","isResolved":` + resolved +
		`,"comments":{"nodes":[{"id":"PRRC_1"}]}}],"pageInfo":{"hasNextPage":` + more + `,"endCursor":"c1"}}}}}}`
}

const otherThreads = `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"id":"PRRT_9","comments":{"nodes":[{"id":"PRRC_9"}]}}],"pageInfo":{"hasNextPage":true,"endCursor":"c1"}}}}}}`

func TestResolve_FindsTheThreadByItsFirstCommentOnWhicheverPage(t *testing.T) {
	f := opened(t)
	sent := asks(t, f, otherThreads, threadsPage("false", "false"), `{"data":{"resolveReviewThread":{}}}`)

	require.NoError(t, f.client.Resolve(context.Background(), 42, drifts))

	assert.Equal(t, "c1", (*sent)[1]["variables"].(map[string]any)["after"])
	assert.Equal(t, map[string]any{"thread": "PRRT_1"}, (*sent)[2]["variables"])
}

func TestResolve_AThreadAlreadyResolvedIsLeftAsItIs(t *testing.T) {
	f := opened(t)
	sent := asks(t, f, threadsPage("true", "false"))

	require.NoError(t, f.client.Resolve(context.Background(), 42, drifts))

	assert.Len(t, *sent, 1)
}

func TestResolve_AThreadThatIsNotListedOrIsRefusedIsAnError(t *testing.T) {
	f := opened(t)
	asks(t, f, threadsPage("false", "false"))
	assert.ErrorContains(t, f.client.Resolve(context.Background(), 42, Thread{ID: "PRRC_2", URL: "https://github.com/x"}), "no thread for comment https://github.com/x")

	f = opened(t)
	asks(t, f, threadsPage("false", "false"), `{"data":null,"errors":[{"message":"Resource not accessible by integration"}]}`)
	assert.ErrorContains(t, f.client.Resolve(context.Background(), 42, drifts), "Resource not accessible by integration")
}
