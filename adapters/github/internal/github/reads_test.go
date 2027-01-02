package github

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const head = surfacev1.Revision("9f2c0000000000000000000000000000000000aa")

func TestPullRequest_ReadsTheChangeAndItsDescriptionTitleFirst(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, pullPath, 200, `{"state":"open","title":"Round amounts","body":"Round every amount.","user":{"id":1},
		"head":{"sha":"`+string(head)+`"},"base":{"ref":"main","repo":{"html_url":"https://github.com/acme/shop"}}}`, nil)

	pr, err := f.client.PullRequest(context.Background(), 42)

	require.NoError(t, err)
	assert.True(t, pr.Open)
	assert.Equal(t, head, pr.Head)
	assert.Equal(t, "main", pr.Target)
	assert.Equal(t, "Round amounts\n\nRound every amount.", pr.Description)
	assert.Equal(t, "https://github.com/acme/shop", pr.Web)
}

func TestPullRequest_IsTheAppsOwnOnlyWhenTheAppOpenedIt(t *testing.T) {
	for author, own := range map[string]bool{`900`: true, `5`: false} {
		f := opened(t)
		f.on(http.MethodGet, pullPath, 200, `{"user":{"id":`+author+`}}`, nil)

		pr, err := f.client.PullRequest(context.Background(), 42)

		require.NoError(t, err)
		assert.Equal(t, own, pr.Own)
	}
}

func TestPullRequest_WithNoBodyIsDescribedByItsTitle(t *testing.T) {
	for _, body := range []string{`null`, `""`} {
		f := opened(t)
		f.on(http.MethodGet, pullPath, 200, `{"state":"closed","title":"Round amounts","body":`+body+`}`, nil)

		pr, err := f.client.PullRequest(context.Background(), 42)

		require.NoError(t, err)
		assert.False(t, pr.Open)
		assert.Equal(t, "Round amounts", pr.Description, body)
	}
}

func TestMergeBase_IsTheHeadsWithTheTargetAsItIsNow(t *testing.T) {
	f := opened(t)
	f.rt.EXPECT().RoundTrip(mock.MatchedBy(func(r *http.Request) bool {
		return r.URL.EscapedPath() == "/repos/acme/shop/compare/refs/heads/release/2%3F0..."+string(head)
	})).RunAndReturn(replying(200, `{"merge_base_commit":{"sha":"41ab000000000000000000000000000000000000"}}`, nil)).Once()

	base, err := f.client.MergeBase(context.Background(), "release/2?0", head)

	require.NoError(t, err)
	assert.Equal(t, surfacev1.Revision("41ab000000000000000000000000000000000000"), base)
}

func TestMergeBase_NoneNamedIsAFailedRead(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, "/repos/acme/shop/compare/refs/heads/main..."+string(head), 200, `{}`, nil)

	_, err := f.client.MergeBase(context.Background(), "main", head)

	var failed *surfacev1.CouldNotRead
	assert.ErrorAs(t, err, &failed)
}

func TestDiscussion_IsPeoplesCommentsNeverPanelsOwn(t *testing.T) {
	f := opened(t)
	pr := PullRequest{number: 42, author: 1}
	f.on(http.MethodGet, "/repos/acme/shop/issues/42/comments", 200, `[
		{"node_id":"IC_author","user":{"id":1,"login":"ada"},"body":"Ready.","created_at":"2026-12-01T10:00:00Z"},
		{"node_id":"IC_panel","user":{"id":900,"login":"panel-review[bot]"},"body":"A review.","created_at":"2026-12-01T10:01:00Z"},
		{"node_id":"IC_member","user":{"id":4,"login":"max"},"body":"Looks off.","created_at":"2026-12-01T10:05:00Z"},
		{"node_id":"IC_other","user":{"id":5,"login":"eve"},"body":"+1","created_at":"2026-12-01T10:06:00Z"}
	]`, nil)
	f.on(http.MethodGet, "/repos/acme/shop/pulls/42/comments", 200, `[
		{"id":10,"node_id":"RC_root","user":{"id":2,"login":"bo"},"body":"Off by one.","created_at":"2026-12-01T10:02:00Z",
		 "path":"a.go","line":12,"start_line":10,"side":"RIGHT","start_side":"RIGHT","subject_type":"line"},
		{"id":11,"node_id":"RC_reply","in_reply_to_id":10,"user":{"id":1,"login":"ada"},"body":"Fixed.","created_at":"2026-12-01T10:03:00Z",
		 "path":"a.go","line":12,"side":"RIGHT","subject_type":"line"},
		{"id":12,"node_id":"RC_removed","user":{"id":3,"login":"cy"},"body":"Why drop it?","created_at":"2026-12-01T10:04:00Z",
		 "path":"b.go","line":3,"side":"LEFT","subject_type":"line"},
		{"id":13,"node_id":"RC_file","user":{"id":3,"login":"cy"},"body":"Split this file.","created_at":"2026-12-01T10:04:30Z",
		 "path":"c.go","subject_type":"file"},
		{"id":14,"node_id":"RC_panel","user":{"id":900,"login":"panel-review[bot]"},"body":"A finding.","created_at":"2026-12-01T10:01:30Z","path":"a.go","line":1,"side":"RIGHT"}
	]`, nil)
	f.on(http.MethodGet, "/repos/acme/shop/pulls/42/reviews", 200, `[
		{"node_id":"PRR_cy","user":{"id":3,"login":"cy"},"body":"Two concerns.","state":"CHANGES_REQUESTED","submitted_at":"2026-12-01T10:07:00Z"},
		{"node_id":"PRR_empty","user":{"id":2,"login":"bo"},"body":"","state":"APPROVED","submitted_at":"2026-12-01T10:08:00Z"},
		{"node_id":"PRR_pending","user":{"id":6,"login":"di"},"body":"Draft.","state":"PENDING"},
		{"node_id":"PRR_panel","user":{"id":900,"login":"panel-review[bot]"},"body":"Panel.","state":"COMMENTED","submitted_at":"2026-12-01T10:09:00Z"}
	]`, nil)

	// One question for each account, however much it wrote; none for the author.
	for login, permission := range map[string]string{"bo": "write", "cy": "admin", "max": "read", "eve": "none"} {
		f.on(http.MethodGet, "/repos/acme/shop/collaborators/"+login+"/permission", 200, `{"permission":"`+permission+`"}`, nil)
	}

	discussion, err := discussed(t, f, pr)

	require.NoError(t, err)
	at := func(s string) time.Time { v, _ := time.Parse(time.RFC3339, s); return v }
	path := func(p string) *string { return &p }
	line := func(n int) *int { return &n }
	root := "RC_root"
	assert.Equal(t, []surfacev1.Comment{
		{ID: "IC_author", Author: "ada", Role: surfacev1.RoleAuthor, Body: "Ready.", At: at("2026-12-01T10:00:00Z")},
		{ID: "RC_root", Author: "bo", Role: surfacev1.RoleWriter, Body: "Off by one.", At: at("2026-12-01T10:02:00Z"), Thread: &root,
			Anchor: &surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: path("a.go"), StartLine: line(10), EndLine: line(12)}},
		{ID: "RC_reply", Author: "ada", Role: surfacev1.RoleAuthor, Body: "Fixed.", At: at("2026-12-01T10:03:00Z"), Thread: &root,
			Anchor: &surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: path("a.go"), StartLine: line(12), EndLine: line(12)}},
		{ID: "RC_removed", Author: "cy", Role: surfacev1.RoleWriter, Body: "Why drop it?", At: at("2026-12-01T10:04:00Z"), Thread: path("RC_removed"),
			Anchor: &surfacev1.Anchor{Kind: surfacev1.AnchorKindFile, Path: path("b.go")}},
		{ID: "RC_file", Author: "cy", Role: surfacev1.RoleWriter, Body: "Split this file.", At: at("2026-12-01T10:04:30Z"), Thread: path("RC_file"),
			Anchor: &surfacev1.Anchor{Kind: surfacev1.AnchorKindFile, Path: path("c.go")}},
		{ID: "IC_member", Author: "max", Role: surfacev1.RoleOther, Body: "Looks off.", At: at("2026-12-01T10:05:00Z")},
		{ID: "IC_other", Author: "eve", Role: surfacev1.RoleOther, Body: "+1", At: at("2026-12-01T10:06:00Z")},
		{ID: "PRR_cy", Author: "cy", Role: surfacev1.RoleWriter, Body: "Two concerns.", At: at("2026-12-01T10:07:00Z")},
	}, discussion)
}

func discussed(t *testing.T, f fixture, pr PullRequest) ([]surfacev1.Comment, error) {
	t.Helper()
	messages, err := f.client.Messages(context.Background(), 42)
	if err != nil {
		return nil, err
	}
	return f.client.PeoplesComments(context.Background(), pr, messages)
}

func TestDiscussion_AnAccountGitHubCannotPlaceFailsTheRead(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, "/repos/acme/shop/issues/42/comments", 200, `[{"node_id":"IC_1","user":{"id":2,"login":"bo"},"body":"Hm.","created_at":"2026-12-01T10:00:00Z"}]`, nil)
	f.on(http.MethodGet, "/repos/acme/shop/pulls/42/comments", 200, `[]`, nil)
	f.on(http.MethodGet, "/repos/acme/shop/pulls/42/reviews", 200, `[]`, nil)
	f.on(http.MethodGet, "/repos/acme/shop/collaborators/bo/permission", 502, ``, nil)

	_, err := discussed(t, f, PullRequest{number: 42})

	assert.True(t, surfacev1.Retryable(err))
}

func TestDiscussion_AFailedPageFailsTheRead(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, "/repos/acme/shop/issues/42/comments", 200, `[]`, nil)
	f.on(http.MethodGet, "/repos/acme/shop/pulls/42/comments", 502, ``, nil)

	_, err := discussed(t, f, PullRequest{number: 42})

	assert.True(t, surfacev1.Retryable(err))
}

// GitHub reads the query as written, so a change to it is a change to what
// Panel asks of GitHub.
const askedOfGraphQL = "query($owner: String!, $name: String!, $number: Int!, $after: String) { repository(owner: $owner, name: $name) { " +
	"pullRequest(number: $number) { closingIssuesReferences(first: 100, after: $after) { " +
	"nodes { number title body repository { nameWithOwner } } pageInfo { hasNextPage endCursor } } } } }"

func graphqlAnswer(t *testing.T, f fixture, after any, body string, header http.Header) {
	f.rt.EXPECT().RoundTrip(mock.MatchedBy(func(r *http.Request) bool {
		if r.Method != http.MethodPost || r.URL.Path != "/graphql" {
			return false
		}
		sent, _ := r.GetBody()
		raw, _ := io.ReadAll(sent)
		var asked struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		require.NoError(t, json.Unmarshal(raw, &asked))
		assert.Equal(t, askedOfGraphQL, strings.Join(strings.Fields(asked.Query), " "))
		return asked.Variables["after"] == after && asked.Variables["number"] == float64(42) && asked.Variables["owner"] == "acme"
	})).RunAndReturn(replying(200, body, header)).Once()
}

func TestClosingIssues_ReadsEveryPageNamingIssuesAsGitHubDoes(t *testing.T) {
	f := opened(t)
	graphqlAnswer(t, f, nil, `{"data":{"repository":{"pullRequest":{"closingIssuesReferences":{
		"nodes":[{"number":12,"title":"Rounding","body":"Amounts drift.","repository":{"nameWithOwner":"Acme/Shop"}}],
		"pageInfo":{"hasNextPage":true,"endCursor":"c1"}}}}}}`, nil)
	graphqlAnswer(t, f, "c1", `{"data":{"repository":{"pullRequest":{"closingIssuesReferences":{
		"nodes":[{"number":3,"title":"Ledger","body":"","repository":{"nameWithOwner":"acme/ledger"}}],
		"pageInfo":{"hasNextPage":false}}}}}}`, nil)

	issues, err := f.client.ClosingIssues(context.Background(), 42)

	require.NoError(t, err)
	assert.Equal(t, []surfacev1.Issue{
		{Reference: "#12", Title: "Rounding", Body: "Amounts drift."},
		{Reference: "acme/ledger#3", Title: "Ledger", Body: ""},
	}, issues)
}

func TestClosingIssues_AnAnswerWithErrorsIsAFailedRead(t *testing.T) {
	f := opened(t)
	graphqlAnswer(t, f, nil, `{"errors":[{"message":"Something went wrong"}]}`, nil)

	_, err := f.client.ClosingIssues(context.Background(), 42)

	var failed *surfacev1.CouldNotRead
	require.ErrorAs(t, err, &failed)
	assert.Contains(t, failed.Message, "Something went wrong")
	assert.False(t, failed.Retryable)
}

func TestClosingIssues_ASpentRateLimitMayBeTriedAgain(t *testing.T) {
	f := opened(t)
	graphqlAnswer(t, f, nil, `{"errors":[{"type":"RATE_LIMITED","message":"API rate limit exceeded"}]}`, http.Header{"X-Ratelimit-Remaining": {"0"}})

	_, err := f.client.ClosingIssues(context.Background(), 42)

	assert.True(t, surfacev1.Retryable(err))
}

func TestClosingIssues_APullRequestGitHubDoesNotHoldIsNotThisAdapters(t *testing.T) {
	f := opened(t)
	graphqlAnswer(t, f, nil, `{"data":{"repository":{"pullRequest":null}}}`, nil)

	_, err := f.client.ClosingIssues(context.Background(), 42)

	var unknown *surfacev1.NotThisAdapters
	assert.ErrorAs(t, err, &unknown)
}

func TestChecks_AreTheHeadsCheckRunsAndStatusesButNotPanelsOwn(t *testing.T) {
	f := opened(t)
	commit := "/repos/acme/shop/commits/" + string(head)
	f.on(http.MethodGet, commit+"/check-runs", 200, `{"total_count":6,"check_runs":[
		{"name":"build","app":{"id":15368},"status":"completed","conclusion":"success","output":{"title":"Built","summary":"All good."}},
		{"name":"Panel","app":{"id":42},"status":"completed","conclusion":"failure","output":{"title":"Blocked","summary":"An earlier review."}},
		{"name":"lint","status":"completed","conclusion":"failure","output":{"title":"","summary":"3 issues"}},
		{"name":"docs","status":"completed","conclusion":"skipped","output":{}},
		{"name":"e2e","status":"in_progress","output":{}},
		{"name":"deploy","status":"completed","conclusion":"timed_out","output":{}},
		{"name":"old","status":"completed","conclusion":"stale","output":{}}
	]}`, nil)
	f.on(http.MethodGet, commit+"/status", 200, `{"statuses":[
		{"context":"ci/legacy","state":"success","description":"Passed"},
		{"context":"ci/slow","state":"pending","description":""},
		{"context":"ci/broken","state":"error","description":"Crashed"}
	]}`, nil)

	checks, err := f.client.Checks(context.Background(), head)

	require.NoError(t, err)
	assert.Equal(t, []surfacev1.Check{
		{Name: "build", State: surfacev1.CheckStateSuccess, Summary: "Built\n\nAll good."},
		{Name: "lint", State: surfacev1.CheckStateFailure, Summary: "3 issues"},
		{Name: "docs", State: surfacev1.CheckStateNeutral, Summary: ""},
		{Name: "e2e", State: surfacev1.CheckStatePending, Summary: ""},
		{Name: "deploy", State: surfacev1.CheckStateFailure, Summary: ""},
		{Name: "old", State: surfacev1.CheckStateNeutral, Summary: ""},
		{Name: "ci/legacy", State: surfacev1.CheckStateSuccess, Summary: "Passed"},
		{Name: "ci/slow", State: surfacev1.CheckStatePending, Summary: ""},
		{Name: "ci/broken", State: surfacev1.CheckStateFailure, Summary: "Crashed"},
	}, checks)
}

func TestChecks_AFailedReadOfEitherKindFailsTheRead(t *testing.T) {
	commit := "/repos/acme/shop/commits/" + string(head)

	f := opened(t)
	f.on(http.MethodGet, commit+"/check-runs", 500, ``, nil)
	_, err := f.client.Checks(context.Background(), head)
	assert.Error(t, err)

	f = opened(t)
	f.on(http.MethodGet, commit+"/check-runs", 200, `{"check_runs":[]}`, nil)
	f.on(http.MethodGet, commit+"/status", 200, `[]`, nil)
	_, err = f.client.Checks(context.Background(), head)
	assert.Error(t, err)
}

func TestGraphQL_IsFoundBesideTheRESTAPI(t *testing.T) {
	for given, graphql := range map[string]string{
		"https://api.github.com":                   "https://api.github.com/graphql",
		"https://github.example.com/api/v3/":       "https://github.example.com/api/graphql",
		"https://github.example.com/prefix/api/v3": "https://github.example.com/prefix/api/graphql",
	} {
		client, err := New(NewMockRoundTripper(t), io.Discard, Options{API: given, AppID: 1})
		require.NoError(t, err)
		assert.Equal(t, graphql, client.graphqlURL().String(), given)
	}
}

func TestMessages_TellPanelsOwnCommentsApartAndWhichThreadEachIsOn(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, "/repos/acme/shop/issues/42/comments", 200, `[
		{"id":1,"node_id":"IC_1","user":{"id":2,"login":"bo"},"body":"/panel why?","created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T10:00:00Z"},
		{"id":2,"node_id":"IC_2","user":{"id":900,"login":"panel-review[bot]"},"body":"Because.","created_at":"2026-12-01T10:01:00Z","updated_at":"2026-12-01T10:02:00Z"}]`, nil)
	f.on(http.MethodGet, pullPath+"/comments", 200, `[
		{"id":3,"node_id":"RC_3","user":{"id":900,"login":"panel-review[bot]"},"body":"Drifts.","created_at":"2026-12-01T10:03:00Z","updated_at":"2026-12-01T10:03:00Z","path":"a.go","line":4,"side":"RIGHT"},
		{"id":4,"node_id":"RC_4","in_reply_to_id":3,"user":{"id":2,"login":"bo"},"body":"/panel how?","created_at":"2026-12-01T10:04:00Z","updated_at":"2026-12-01T10:04:00Z","path":"a.go","line":4,"side":"RIGHT"}]`, nil)

	got, err := f.client.Messages(context.Background(), 42)

	require.NoError(t, err)
	path, line := "a.go", 4
	on := &CodeThread{Root: 3, ID: "RC_3", Anchor: &surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: &path, StartLine: &line, EndLine: &line}}
	assert.Equal(t, []Message{
		{Number: 1, ID: "IC_1", By: Account{ID: 2, Login: "bo"}, Body: "/panel why?", At: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)},
		{Number: 2, ID: "IC_2", By: Account{ID: 900, Login: "panel-review[bot]"}, Body: "Because.", At: time.Date(2026, 12, 1, 10, 1, 0, 0, time.UTC), Own: true, Edited: true},
		{Number: 3, ID: "RC_3", By: Account{ID: 900, Login: "panel-review[bot]"}, Body: "Drifts.", At: time.Date(2026, 12, 1, 10, 3, 0, 0, time.UTC), Own: true, On: on},
		{Number: 4, ID: "RC_4", By: Account{ID: 2, Login: "bo"}, Body: "/panel how?", At: time.Date(2026, 12, 1, 10, 4, 0, 0, time.UTC), On: on},
	}, got)
}

func TestComment_GoesToThePullRequestsConversation(t *testing.T) {
	f := opened(t)
	sent := asks(t, f, `{"id":9}`)

	require.NoError(t, f.client.Comment(context.Background(), 42, "Because."))

	assert.Equal(t, []map[string]any{{"path": "/repos/acme/shop/issues/42/comments", "body": "Because."}}, *sent)
}
