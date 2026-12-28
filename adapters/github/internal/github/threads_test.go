package github

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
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

func TestUnresolve_UndoesOnlyTheAuthorsResolution(t *testing.T) {
	resolvedBy := func(by string) string {
		return strings.Replace(threadsPage("true", "false"), `"isResolved":true`, `"isResolved":true,"resolvedBy":`+by, 1)
	}
	for name, tc := range map[string]struct {
		listed     string
		unresolves bool
		open       bool
	}{
		"the author":                     {resolvedBy(`{"databaseId":7,"login":"ann"}`), true, true},
		"another person":                 {resolvedBy(`{"databaseId":8,"login":"jo"}`), false, false},
		"a program":                      {resolvedBy("null"), false, false},
		"nobody, as it was opened again": {threadsPage("false", "false"), false, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := opened(t)
			answers := []string{tc.listed}
			if tc.unresolves {
				answers = append(answers, `{"data":{"unresolveReviewThread":{}}}`)
			}
			sent := asks(t, f, answers...)

			open, err := f.client.Unresolve(context.Background(), PullRequest{number: 42, author: 7}, drifts)

			require.NoError(t, err)
			assert.Equal(t, tc.open, open)
			if tc.unresolves {
				assert.Contains(t, (*sent)[1]["query"], "unresolveReviewThread")
				assert.Equal(t, map[string]any{"thread": "PRRT_1"}, (*sent)[1]["variables"])
			}
		})
	}
}

// GitHub returns a bot's account as a User too, told apart only by its login.
func TestResolutions_TellAPersonFromTheAuthorAndFromAProgram(t *testing.T) {
	thread := func(comment, resolved, by string) string {
		return `{"id":"T","isResolved":` + resolved + `,"resolvedBy":` + by + `,"comments":{"nodes":[{"id":"` + comment + `"}]}}`
	}
	page := func(more string, threads ...string) string {
		return `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[` + strings.Join(threads, ",") + `],"pageInfo":{"hasNextPage":` + more + `,"endCursor":"c1"}}}}}}`
	}
	f := opened(t)
	asks(t, f,
		page("true", thread("open", "false", "null"), thread("author", "true", `{"databaseId":7,"login":"author"}`), thread("person", "true", `{"databaseId":8,"login":"reviewer"}`)),
		page("false", thread("bot", "true", `{"databaseId":9,"login":"helper[bot]"}`), thread("nobody", "true", "null")))

	got, err := f.client.Resolutions(context.Background(), PullRequest{number: 42, author: 7})

	require.NoError(t, err)
	assert.Equal(t, map[string]Resolution{
		"author": {By: surfacev1.ThreadResolvedByAuthor, Login: "author"},
		"person": {By: surfacev1.ThreadResolvedByPerson, Login: "reviewer"},
		"bot":    {By: surfacev1.ThreadResolvedByProgram, Login: "helper[bot]"},
		"nobody": {By: surfacev1.ThreadResolvedByProgram},
	}, got)
}

// A member or a collaborator may only be able to read, so GitHub is asked.
func TestRole_OnlySomeoneGitHubSaysCanWriteIsAWriter(t *testing.T) {
	pr := PullRequest{number: 42, author: 7}
	for name, tc := range map[string]struct {
		by     Account
		status int
		says   string
		want   surfacev1.Role
	}{
		"the author":          {by: Account{ID: 7, Login: "ann"}, want: surfacev1.RoleAuthor},
		"an admin":            {Account{ID: 8, Login: "jo"}, 200, `{"permission":"admin"}`, surfacev1.RoleWriter},
		"a writer":            {Account{ID: 8, Login: "jo"}, 200, `{"permission":"write"}`, surfacev1.RoleWriter},
		"a reader":            {Account{ID: 8, Login: "jo"}, 200, `{"permission":"read"}`, surfacev1.RoleOther},
		"nobody GitHub knows": {Account{ID: 8, Login: "jo"}, 404, `{"message":"Not Found"}`, surfacev1.RoleOther},
		"a bot":               {by: Account{ID: 9, Login: "helper[bot]"}, want: surfacev1.RoleOther},
		"an account now gone": {want: surfacev1.RoleOther},
	} {
		t.Run(name, func(t *testing.T) {
			f := opened(t)
			if tc.status != 0 {
				f.on(http.MethodGet, "/repos/acme/shop/collaborators/jo/permission", tc.status, tc.says, nil)
			}

			got, err := f.client.Role(context.Background(), pr, tc.by)

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}

	gone, err := opened(t).client.Role(context.Background(), PullRequest{number: 42}, Account{})
	require.NoError(t, err)
	assert.Equal(t, surfacev1.RoleOther, gone, "an author and a writer whose accounts are both gone are not the same person")

	f := opened(t)
	f.on(http.MethodGet, "/repos/acme/shop/collaborators/jo/permission", 403, `{"message":"Resource not accessible by integration"}`, nil)
	_, err = f.client.Role(context.Background(), pr, Account{ID: 8, Login: "jo"})
	assert.ErrorContains(t, err, "Resource not accessible by integration")
}
