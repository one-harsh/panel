package contract_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/gitlab/internal/adapter"
	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
	"github.com/one-harsh/panel/protocol/surface/v1/client"
	"github.com/one-harsh/panel/protocol/surface/v1/server"
)

const (
	token     = "glpat-atokenthatmustneverleak"
	head      = surfacev1.Revision("9f2c0000000000000000000000000000000000aa")
	mergeBase = surfacev1.Revision("41ab000000000000000000000000000000000000")
	tip       = "77de000000000000000000000000000000000000"
	project   = "/git/api/v4/projects/7"
)

var (
	asked  = surfacev1.InitializeParams{Versions: []surfacev1.Version{surfacev1.Version1}, Repository: "acme/tools/shop", Change: "42"}
	change = surfacev1.Change{Repository: "acme/tools/shop", Head: head, Target: "main", MergeBase: mergeBase}
	review = surfacev1.Publication{
		Verdict:         surfacev1.Verdict{Outcome: surfacev1.OutcomeApprovableClean, Holds: []surfacev1.Outcome{surfacev1.OutcomeApprovableClean}},
		Risks:           []surfacev1.Risk{},
		Shortfalls:      []surfacev1.Shortfall{},
		Findings:        []surfacev1.Finding{},
		Excluded:        []surfacev1.Exclusion{},
		RulesNotApplied: []surfacev1.RuleNotApplied{},
		Usage:           []surfacev1.PersonaUsage{},
	}
)

func serving(t *testing.T, base http.RoundTripper, log io.Writer, options adapter.Options) *client.Client {
	t.Helper()
	host, err := gitlab.New(base, log, gitlab.Options{BaseURL: "https://example.test/git", Token: token})
	require.NoError(t, err)
	toAdapter, fromPanel := io.Pipe()
	toPanel, fromAdapter := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- server.Serve(context.Background(), toAdapter, fromAdapter, adapter.New(host, log, options))
		_ = fromAdapter.Close()
	}()
	calling, err := client.New(jsonrpc.NewStream(toPanel, fromPanel), client.Options{Timeout: 10 * time.Second})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, calling.Close(context.Background()))
		select {
		case err := <-done:
			assert.NoError(t, err)
		case <-time.After(10 * time.Second):
			assert.Fail(t, "the adapter did not end once its input closed")
		}
	})
	return calling
}

type responder func(*http.Request) (*http.Response, error)

func answering(status int, body string) responder {
	return func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
}

func asking(path string) any {
	return mock.MatchedBy(func(r *http.Request) bool {
		return r.Method == http.MethodGet && r.URL.EscapedPath() == path && r.Header.Get("PRIVATE-TOKEN") == token
	})
}

// Every comment Panel has in these tests, edited by nobody or, for those given,
// by another user.
func editorsOf(base *MockRoundTripper, edited ...int) *MockRoundTripper_RoundTrip_Call {
	return base.EXPECT().RoundTrip(mock.MatchedBy(func(r *http.Request) bool {
		if r.URL.EscapedPath() != "/git/api/graphql" {
			return false
		}
		sent, err := r.GetBody()
		if err != nil {
			return false
		}
		asked, err := io.ReadAll(sent)
		return err == nil && strings.Contains(string(asked), "notes(filter: ONLY_COMMENTS")
	})).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		notes := []string{}
		for id := 300; id <= 401; id++ {
			editor := `null`
			if slices.Contains(edited, id) {
				editor = `{"id":"gid://gitlab/User/12"}`
			}
			notes = append(notes, fmt.Sprintf(`{"id":"gid://gitlab/DiffNote/%d","author":{"id":"gid://gitlab/User/900"},"lastEditedBy":%s}`, id, editor))
		}
		return answering(200, `{"data":{"projects":{"nodes":[{"mergeRequest":{"notes":{"nodes":[`+strings.Join(notes, ",")+`],"pageInfo":{}}}}]}}}`)(r)
	})
}

func mergeRequest(state string) string {
	return `{"project_id":7,"state":"` + state + `","title":"Round amounts","description":"Round every amount.","author":{"id":6},"sha":"` + string(head) + `","target_branch":"main","web_url":"https://example.test/git/acme/tools/shop/-/merge_requests/42"}`
}

// The calls succeed and fail in different ways, to check that the token never
// reaches the log or an answer.
func TestSession_AReviewReadsTheMergeRequestAndPublishesOnce(t *testing.T) {
	ctx := context.Background()
	base := NewMockRoundTripper(t)
	base.EXPECT().RoundTrip(asking("/git/api/v4/projects/acme%2Ftools%2Fshop/merge_requests/42")).RunAndReturn(answering(200, mergeRequest("opened"))).Once()
	base.EXPECT().RoundTrip(asking("/git/api/v4/personal_access_tokens/self")).RunAndReturn(answering(200, `{"scopes":["api"]}`)).Once()
	base.EXPECT().RoundTrip(asking("/git/api/v4/user")).RunAndReturn(answering(200, `{"id":900}`)).Once()
	base.EXPECT().RoundTrip(asking(project + "/members/all/900")).RunAndReturn(answering(404, `{"message":"404 Not found"}`)).Once()
	base.EXPECT().RoundTrip(asking(project + "/merge_requests/42")).RunAndReturn(answering(200, mergeRequest("opened"))).Twice()
	base.EXPECT().RoundTrip(asking(project + "/repository/branches/main")).RunAndReturn(answering(200, `{"commit":{"id":"`+tip+`"}}`)).Twice()
	base.EXPECT().RoundTrip(asking(project + "/repository/merge_base")).RunAndReturn(answering(200, `{"id":"`+string(mergeBase)+`"}`)).Twice()
	base.EXPECT().RoundTrip(asking(project + "/merge_requests/42")).RunAndReturn(answering(401, `{"message":"401 Unauthorized"}`)).Once()
	base.EXPECT().RoundTrip(asking(project+"/merge_requests/42")).Return(nil, errors.New("connection reset by peer")).Once()
	base.EXPECT().RoundTrip(asking(project + "/merge_requests/42")).RunAndReturn(answering(200, mergeRequest("merged"))).Once()
	base.EXPECT().RoundTrip(asking(project + "/merge_requests/42/discussions")).RunAndReturn(answering(200,
		`[{"id":"c1","notes":[{"id":290,"body":"It rounds once.","author":{"id":6,"username":"ann"},"created_at":"2026-12-20T10:00:00Z","internal":false}]}]`)).Once()
	base.EXPECT().RoundTrip(asking(project + "/merge_requests/42/award_emoji")).RunAndReturn(answering(403, `{"message":"403 Forbidden"}`)).Once()
	posted := publishingTo(t, base)
	var log strings.Builder
	calling := serving(t, base, &log, adapter.Options{})

	initialized, err := calling.Initialize(ctx, asked)
	require.NoError(t, err)
	yes, no := true, false
	assert.Equal(t, surfacev1.InitializeResult{Version: surfacev1.Version1, Capabilities: surfacev1.Capabilities{
		Reads:   &surfacev1.CapabilitiesReads{Discussion: &yes},
		Threads: &surfacev1.CapabilitiesThreads{Lines: &yes, Files: &yes, Replies: &yes, Resolving: &yes}, Record: &yes, PreviousReview: &yes, Acknowledge: &yes, Conversation: &yes,
		Actions: &surfacev1.CapabilitiesActions{Approve: &no, RequestChanges: &no, Check: &no}}}, initialized)

	require.ErrorAs(t, calling.Acknowledge(ctx, surfacev1.AcknowledgeParams{Request: "42"}), new(*surfacev1.NotPermitted), "a refused reaction leaves the session usable")

	read, err := calling.ReadChange(ctx)
	require.NoError(t, err)
	assert.Equal(t, surfacev1.ReadChangeResult{Change: change, Description: "Round amounts\n\nRound every amount.", Discussion: []surfacev1.Comment{
		{ID: "290", Author: "ann", Role: surfacev1.RoleAuthor, Body: "It rounds once.", At: time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)}}, Answers: []surfacev1.GivenAnswer{}}, read,
		"what is not offered is left out, never empty")

	stands, err := calling.StillStands(ctx, surfacev1.StillStandsParams{Change: change})
	require.NoError(t, err)
	assert.Equal(t, surfacev1.StillStandsResult{Stands: true, Now: &change}, stands)

	_, refused := calling.StillStands(ctx, surfacev1.StillStandsParams{Change: change})
	require.ErrorAs(t, refused, new(*surfacev1.NotPermitted))
	_, unread := calling.StillStands(ctx, surfacev1.StillStandsParams{Change: change})
	require.True(t, surfacev1.Retryable(unread))

	merged, err := calling.StillStands(ctx, surfacev1.StillStandsParams{Change: change})
	require.NoError(t, err)
	assert.Equal(t, surfacev1.StillStandsResult{Stands: false}, merged)

	record := "1.H4sI+/8="
	publishing := surfacev1.PublishParams{Key: "k", Change: change, Review: threaded(), Record: &record,
		Actions: surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesLeave, Check: surfacev1.ActionsCheckNone}}
	for range 2 {
		published, err := calling.Publish(ctx, publishing)
		require.NoError(t, err, "the second finds the first, and posts nothing")
		assert.Equal(t, []surfacev1.Placement{{Finding: "f1", Thread: "d1"}, {Finding: "f2", Thread: "d2"}, {Finding: "f3", Thread: "d3"}}, published.Threads)
	}
	require.Len(t, *posted, 5)
	assert.Contains(t, (*posted)[0], `"new_line":2`)
	assert.Contains(t, (*posted)[1], `"position_type":"file"`)
	assert.Contains(t, (*posted)[2], `"new_line":1`)
	assert.Contains(t, (*posted)[3], `"in_reply_to_discussion_id":"d0","resolve_discussion":true`)
	assert.Contains(t, (*posted)[4], "# Blocked")

	kept, err := calling.ReadRecord(ctx)
	require.NoError(t, err)
	assert.Equal(t, surfacev1.ReadRecordResult{Record: &record}, kept)
	previous, err := calling.ReadPrevious(ctx)
	require.NoError(t, err)
	require.Len(t, previous.Threads, 4)
	f1 := "f1"
	assert.Equal(t, surfacev1.Thread{Thread: "d1", Finding: &f1, Replies: []surfacev1.Reply{{ID: "400", By: "ann", Role: surfacev1.RoleAuthor, Body: "It rounds once."}}}, previous.Threads[0])

	answered, err := json.Marshal([]any{initialized, read, stands, merged, kept, previous, refused.Error(), unread.Error(), *posted})
	require.NoError(t, err)
	assert.NotContains(t, string(answered)+log.String(), token)
}

func threaded() surfacev1.Publication {
	path, line := "orders.py", 2
	said := review
	said.Verdict = surfacev1.Verdict{Outcome: surfacev1.OutcomeBlocked, Holds: []surfacev1.Outcome{surfacev1.OutcomeBlocked}}
	for i, anchor := range []surfacev1.Anchor{
		{Kind: surfacev1.AnchorKindLines, Path: &path, StartLine: &line, EndLine: &line},
		{Kind: surfacev1.AnchorKindFile, Path: &path},
		{Kind: surfacev1.AnchorKindChange},
	} {
		said.Findings = append(said.Findings, surfacev1.Finding{ID: fmt.Sprintf("f%d", i+1), Lens: "correctness", Severity: surfacev1.FindingSeverityBlocking, Anchor: anchor,
			Substance: surfacev1.Substance{Problem: "Totals drift", Impact: "Buyers overpay", Remedy: "Round once"},
			Quotes:    []surfacev1.Quote{{Source: surfacev1.QuoteSourceDescription, Text: "Round every amount."}}})
	}
	said.Closed = []surfacev1.ClosedFinding{{ID: "f0", Anchor: surfacev1.Anchor{Kind: surfacev1.AnchorKindChange}, Problem: "Tax drifts", Cause: surfacev1.ClosedFindingCauseFixed, At: &change.Head}}
	return said
}

// Answers one publication as GitLab documents it, then lists what it was sent.
// Returns every body posted.
func publishingTo(t *testing.T, base *MockRoundTripper) *[]string {
	t.Helper()
	const mr = project + "/merge_requests/42"
	posting := func(path string) any {
		return mock.MatchedBy(func(r *http.Request) bool {
			return r.Method == http.MethodPost && r.URL.EscapedPath() == path && r.Header.Get("PRIVATE-TOKEN") == token
		})
	}
	var posted []string
	keeping := func(status int, body string) responder {
		return func(r *http.Request) (*http.Response, error) {
			sent, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			posted = append(posted, string(sent))
			return answering(status, body)(r)
		}
	}
	note := func(id int, body string, resolved bool) map[string]any {
		return map[string]any{"id": id, "body": body, "resolved": resolved, "author": map[string]int{"id": 900}}
	}
	discussing := func(discussions ...any) string {
		listed, err := json.Marshal(discussions)
		require.NoError(t, err)
		return string(listed)
	}
	const earlier = "Tax drifts.\n\n<!-- panel:finding:f0 -->"
	base.EXPECT().RoundTrip(asking(mr + "/discussions")).RunAndReturn(answering(200, discussing(
		map[string]any{"id": "d0", "notes": []any{note(300, earlier, false)}}))).Once()
	base.EXPECT().RoundTrip(asking(mr + "/draft_notes")).RunAndReturn(answering(200, `[]`)).Once()
	base.EXPECT().RoundTrip(asking(mr + "/versions")).RunAndReturn(answering(200, `[{"id":110}]`)).Once()
	base.EXPECT().RoundTrip(asking(mr + "/versions/110")).RunAndReturn(answering(200, `{"base_commit_sha":"`+string(mergeBase)+`","start_commit_sha":"`+tip+`","head_commit_sha":"`+string(head)+
		`","diffs":[{"old_path":"orders.py","new_path":"orders.py","diff":"@@ -1 +1,2 @@\n total\n+tax\n"}]}`)).Once()
	base.EXPECT().RoundTrip(posting(mr + "/draft_notes")).RunAndReturn(keeping(201, `{"id":5}`)).Times(4)
	base.EXPECT().RoundTrip(asking(mr)).RunAndReturn(answering(200, mergeRequest("opened"))).Once()
	base.EXPECT().RoundTrip(posting(mr + "/draft_notes/bulk_publish")).RunAndReturn(keeping(204, ``)).Once()
	base.EXPECT().RoundTrip(asking(mr + "/discussions")).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		var discussions []any
		for i, each := range posted {
			var sent struct {
				Note       string `json:"note"`
				Discussion string `json:"in_reply_to_discussion_id"`
				Resolve    bool   `json:"resolve_discussion"`
			}
			require.NoError(t, json.Unmarshal([]byte(each), &sent))
			id, notes := fmt.Sprintf("d%d", i+1), []any{note(301+i, sent.Note, sent.Resolve)}
			if i == 0 {
				notes = append(notes, map[string]any{"id": 400, "body": "It rounds once.", "author": map[string]any{"id": 6, "username": "ann"}})
			}
			if sent.Discussion != "" {
				id, notes = sent.Discussion, append([]any{note(300, earlier, sent.Resolve)}, notes...)
			}
			discussions = append(discussions, map[string]any{"id": id, "notes": notes})
		}
		return answering(200, discussing(discussions...))(r)
	}).Times(4)
	editorsOf(base).Times(5)
	base.EXPECT().RoundTrip(posting("/git/api/graphql")).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		var summary struct {
			Note string `json:"note"`
		}
		require.NoError(t, json.Unmarshal([]byte(posted[4]), &summary))
		shown, err := json.Marshal(map[string]any{"data": map[string]any{"note": map[string]any{
			"body": summary.Note, "author": map[string]string{"id": "gid://gitlab/User/900"}, "lastEditedBy": nil}}})
		require.NoError(t, err)
		return answering(200, string(shown))(r)
	}).Once()
	return &posted
}

// GitLab can publish the reply and leave its thread resolved.
func TestSession_AThreadItsAuthorResolvedIsReopenedAndARetryDoesOnlyWhatIsMissing(t *testing.T) {
	ctx := context.Background()
	const mr = project + "/merge_requests/42"
	sending := func(method, path string) any {
		return mock.MatchedBy(func(r *http.Request) bool { return r.Method == method && r.URL.EscapedPath() == path })
	}
	base := NewMockRoundTripper(t)
	base.EXPECT().RoundTrip(asking("/git/api/v4/projects/acme%2Ftools%2Fshop/merge_requests/42")).RunAndReturn(answering(200, mergeRequest("opened"))).Once()
	base.EXPECT().RoundTrip(asking("/git/api/v4/personal_access_tokens/self")).RunAndReturn(answering(200, `{"scopes":["api"]}`)).Once()
	base.EXPECT().RoundTrip(asking("/git/api/v4/user")).RunAndReturn(answering(200, `{"id":900}`)).Once()
	base.EXPECT().RoundTrip(asking(project + "/members/all/900")).RunAndReturn(answering(404, `{"message":"404 Not found"}`)).Once()
	panels := func(id int, body string) map[string]any {
		return map[string]any{"id": id, "body": body, "author": map[string]int{"id": 900}}
	}
	first := panels(300, "Totals drift.\n\n<!-- panel:finding:f1 -->")
	first["resolved"], first["resolved_at"], first["resolved_by"] = true, "2026-12-20T10:00:00Z", map[string]any{"id": 6, "username": "ann"}
	var reply, summary string
	base.EXPECT().RoundTrip(asking(mr + "/discussions")).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		notes := []any{first}
		if reply != "" {
			notes = append(notes, panels(301, reply))
		}
		discussions := []any{map[string]any{"id": "d0", "notes": notes}}
		if summary != "" {
			discussions = append(discussions, map[string]any{"id": "d1", "notes": []any{panels(400, summary)}})
		}
		listed, err := json.Marshal(discussions)
		require.NoError(t, err)
		return answering(200, string(listed))(r)
	}).Times(3)
	editorsOf(base).Times(3)
	base.EXPECT().RoundTrip(asking(mr + "/draft_notes")).RunAndReturn(answering(200, `[]`)).Once()
	base.EXPECT().RoundTrip(sending(http.MethodPost, mr+"/draft_notes")).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		var sent struct {
			Note       string `json:"note"`
			Discussion string `json:"in_reply_to_discussion_id"`
			Resolve    *bool  `json:"resolve_discussion"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
		assert.Equal(t, "d0", sent.Discussion)
		assert.False(t, *sent.Resolve, "published, the reply reopens its thread")
		assert.True(t, strings.HasPrefix(sent.Note, "**Reopened** at `9f2c000`: this still holds. Totals still drift\\."), sent.Note)
		reply = sent.Note
		return answering(201, `{"id":5}`)(r)
	}).Once()
	base.EXPECT().RoundTrip(asking(mr)).RunAndReturn(answering(200, mergeRequest("opened"))).Once()
	base.EXPECT().RoundTrip(sending(http.MethodPost, mr+"/draft_notes/bulk_publish")).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		var sent struct {
			Note string `json:"note"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
		summary = sent.Note
		return answering(204, ``)(r)
	}).Once()
	base.EXPECT().RoundTrip(sending(http.MethodPut, mr+"/discussions/d0")).RunAndReturn(answering(403, `{"message":"403 Forbidden"}`)).Once()
	base.EXPECT().RoundTrip(sending(http.MethodPut, mr+"/discussions/d0")).RunAndReturn(answering(200, `{"id":"d0"}`)).Once()
	calling := serving(t, base, io.Discard, adapter.Options{})
	_, err := calling.Initialize(ctx, asked)
	require.NoError(t, err)

	yes, reason := true, "Totals still drift."
	reopened := threaded()
	reopened.Findings, reopened.Closed = reopened.Findings[:1], nil
	reopened.Findings[0].Reopen, reopened.Findings[0].Reason = &yes, &reason
	publishing := surfacev1.PublishParams{Key: "k", Change: change, Review: reopened,
		Actions: surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesLeave, Check: surfacev1.ActionsCheckNone}}
	_, err = calling.Publish(ctx, publishing)
	var failed *surfacev1.CouldNotPublish
	require.ErrorAs(t, err, &failed)
	assert.True(t, failed.Published)

	_, err = calling.Publish(ctx, publishing)
	require.NoError(t, err, "the retry only reopens the thread")
}

func TestSession_AnAnswerOnARisksThreadThatGitLabDropsIsPostedByTheRetryAndReadBack(t *testing.T) {
	ctx := context.Background()
	const mr = project + "/merge_requests/42"
	posting := func(path string) any {
		return mock.MatchedBy(func(r *http.Request) bool { return r.Method == http.MethodPost && r.URL.EscapedPath() == path })
	}
	base := NewMockRoundTripper(t)
	base.EXPECT().RoundTrip(asking("/git/api/v4/projects/acme%2Ftools%2Fshop/merge_requests/42")).RunAndReturn(answering(200, mergeRequest("opened"))).Once()
	base.EXPECT().RoundTrip(asking("/git/api/v4/personal_access_tokens/self")).RunAndReturn(answering(200, `{"scopes":["api"]}`)).Once()
	base.EXPECT().RoundTrip(asking("/git/api/v4/user")).RunAndReturn(answering(200, `{"id":900}`)).Once()
	base.EXPECT().RoundTrip(asking(project + "/members/all/900")).RunAndReturn(answering(404, `{"message":"404 Not found"}`)).Once()
	note := func(id, by int, body string) map[string]any {
		return map[string]any{"id": id, "body": body, "author": map[string]any{"id": by, "username": "ann"}}
	}
	discussions := []any{map[string]any{"id": "d0", "notes": []any{note(300, 900, "Deletes orders.\n\n<!-- panel:risk:r1 -->"), note(301, 6, "We have backups.")}}}
	base.EXPECT().RoundTrip(asking(mr + "/discussions")).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		listed, err := json.Marshal(discussions)
		require.NoError(t, err)
		return answering(200, string(listed))(r)
	})
	editorsOf(base)
	base.EXPECT().RoundTrip(asking(mr + "/draft_notes")).RunAndReturn(answering(200, `[]`)).Twice()
	var reply string
	base.EXPECT().RoundTrip(posting(mr + "/draft_notes")).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		var sent struct {
			Note       string `json:"note"`
			Discussion string `json:"in_reply_to_discussion_id"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
		assert.Equal(t, "d0", sent.Discussion)
		assert.True(t, strings.HasPrefix(sent.Note, "**Still a risk** at `9f2c000`. Nothing shows a backup\\."), sent.Note)
		reply = sent.Note
		return answering(201, `{"id":5}`)(r)
	}).Twice()
	base.EXPECT().RoundTrip(asking(mr)).RunAndReturn(answering(200, mergeRequest("opened"))).Twice()
	published := 0
	base.EXPECT().RoundTrip(posting(mr + "/draft_notes/bulk_publish")).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		var sent struct {
			Note string `json:"note"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
		if published++; published == 1 {
			discussions = append(discussions, map[string]any{"id": "d1", "notes": []any{note(400, 900, sent.Note)}})
		} else {
			assert.Empty(t, sent.Note, "the summary is out already")
			first := discussions[0].(map[string]any)
			first["notes"] = append(first["notes"].([]any), note(401, 900, reply))
		}
		return answering(204, ``)(r)
	}).Twice()
	calling := serving(t, base, io.Discard, adapter.Options{})
	_, err := calling.Initialize(ctx, asked)
	require.NoError(t, err)

	id, anchor := "r1", surfacev1.Anchor{Kind: surfacev1.AnchorKindChange}
	standing := review
	standing.Risks = []surfacev1.Risk{{ID: &id, Anchor: &anchor, Source: surfacev1.RiskSourceScout, Reason: "Deletes orders", Answer: &surfacev1.Answer{To: "first", Reason: "Nothing shows a backup."}}}
	publishing := surfacev1.PublishParams{Key: "k", Change: change, Review: standing,
		Actions: surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesLeave, Check: surfacev1.ActionsCheckNone}}
	_, err = calling.Publish(ctx, publishing)
	assert.True(t, surfacev1.Retryable(err), "GitLab dropped the answer")
	_, err = calling.Publish(ctx, publishing)
	require.NoError(t, err)
	_, err = calling.Publish(ctx, publishing)
	require.NoError(t, err, "answered once")

	previous, err := calling.ReadPrevious(ctx)
	require.NoError(t, err)
	assert.Equal(t, []surfacev1.Thread{{Thread: "d0", Risk: &id, Answered: []string{"first"},
		Replies: []surfacev1.Reply{{ID: "301", By: "ann", Role: surfacev1.RoleAuthor, Body: "We have backups."}}}}, previous.Threads)
}

func TestSession_AnEditedThreadSettlesNothingAndIsToldOnceWhereItsRiskContinues(t *testing.T) {
	ctx := context.Background()
	const mr = project + "/merge_requests/42"
	posting := func(path string) any {
		return mock.MatchedBy(func(r *http.Request) bool { return r.Method == http.MethodPost && r.URL.EscapedPath() == path })
	}
	base := NewMockRoundTripper(t)
	base.EXPECT().RoundTrip(asking("/git/api/v4/projects/acme%2Ftools%2Fshop/merge_requests/42")).RunAndReturn(answering(200, mergeRequest("opened"))).Once()
	base.EXPECT().RoundTrip(asking("/git/api/v4/personal_access_tokens/self")).RunAndReturn(answering(200, `{"scopes":["api"]}`)).Once()
	base.EXPECT().RoundTrip(asking("/git/api/v4/user")).RunAndReturn(answering(200, `{"id":900}`)).Once()
	base.EXPECT().RoundTrip(asking(project + "/members/all/900")).RunAndReturn(answering(404, `{"message":"404 Not found"}`)).Once()
	note := func(id int, body string) map[string]any {
		return map[string]any{"id": id, "body": body, "author": map[string]any{"id": 900}}
	}
	edited := note(300, "Typo in a name.\n\n<!-- panel:risk:r1 -->")
	edited["resolved"], edited["resolved_at"], edited["resolved_by"] = true, "2026-12-20T10:00:00Z", map[string]any{"id": 12, "username": "jo"}
	old := map[string]any{"id": "d0", "notes": []any{edited}}
	discussions := []any{old}
	base.EXPECT().RoundTrip(asking(mr + "/discussions")).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		listed, err := json.Marshal(discussions)
		require.NoError(t, err)
		return answering(200, string(listed))(r)
	})
	editorsOf(base, 300)
	base.EXPECT().RoundTrip(asking(mr + "/draft_notes")).RunAndReturn(answering(200, `[]`)).Once()
	base.EXPECT().RoundTrip(asking(mr + "/versions")).RunAndReturn(answering(200, `[{"id":110}]`)).Once()
	base.EXPECT().RoundTrip(asking(mr + "/versions/110")).RunAndReturn(answering(200, `{"base_commit_sha":"`+string(mergeBase)+`","start_commit_sha":"`+tip+`","head_commit_sha":"`+string(head)+
		`","diffs":[{"old_path":"orders.py","new_path":"orders.py","diff":"@@ -1 +1,2 @@\n total\n+tax\n"}]}`)).Once()
	base.EXPECT().RoundTrip(asking(mr)).RunAndReturn(answering(200, mergeRequest("opened"))).Once()
	keeping := func(id string, at int) responder {
		return func(r *http.Request) (*http.Response, error) {
			var sent struct {
				Note string `json:"note"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
			discussions = append(discussions, map[string]any{"id": id, "notes": []any{note(at, sent.Note)}})
			return answering(201, `{"id":5}`)(r)
		}
	}
	base.EXPECT().RoundTrip(posting(mr + "/draft_notes")).RunAndReturn(keeping("d1", 305)).Once()
	base.EXPECT().RoundTrip(posting(mr + "/draft_notes/bulk_publish")).RunAndReturn(keeping("d2", 400)).Once()
	base.EXPECT().RoundTrip(posting(mr + "/discussions/d0/notes")).RunAndReturn(answering(502, ``)).Once()
	base.EXPECT().RoundTrip(posting(mr + "/discussions/d0/notes")).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		var sent struct {
			Body string `json:"body"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
		assert.Contains(t, sent.Body, "The risk continues [here](https://example.test/git/acme/tools/shop/-/merge_requests/42#note_305).")
		old["notes"] = append(old["notes"].([]any), note(401, sent.Body))
		return answering(201, `{"id":401}`)(r)
	}).Once()
	calling := serving(t, base, io.Discard, adapter.Options{})
	_, err := calling.Initialize(ctx, asked)
	require.NoError(t, err)

	previous, err := calling.ReadPrevious(ctx)
	require.NoError(t, err)
	assert.Empty(t, previous.Threads, "resolving an edited thread settles nothing")

	id, path := "r1", "orders.py"
	standing := review
	standing.Risks = []surfacev1.Risk{{ID: &id, Anchor: &surfacev1.Anchor{Kind: surfacev1.AnchorKindFile, Path: &path}, Source: surfacev1.RiskSourceScout, Reason: "Deletes orders"}}
	publishing := surfacev1.PublishParams{Key: "k", Change: change, Review: standing,
		Actions: surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesLeave, Check: surfacev1.ActionsCheckNone}}
	_, err = calling.Publish(ctx, publishing)
	assert.True(t, surfacev1.Retryable(err), "GitLab did not take the reply")
	for range 2 {
		_, err = calling.Publish(ctx, publishing)
		require.NoError(t, err, "a retry posts only the reply, and once")
	}
}

func TestSession_AMergeRequestGitLabDoesNotShowDoesNotStart(t *testing.T) {
	base := NewMockRoundTripper(t)
	base.EXPECT().RoundTrip(mock.Anything).RunAndReturn(answering(404, `{"message":"404 Project Not Found"}`)).Once()

	_, err := serving(t, base, io.Discard, adapter.Options{}).Initialize(context.Background(), asked)

	var unknown *surfacev1.NotThisAdapters
	require.ErrorAs(t, err, &unknown)
	assert.Contains(t, unknown.Message, "404 Project Not Found")
}

func TestSession_ConfidentialTextReachesPanelOnlyWhenTheOperatorSaysSoAndTheLogNever(t *testing.T) {
	const private = "the unpatched hole"
	for name, options := range map[string]adapter.Options{"by default": {}, "taken in": {IncludeConfidential: true}} {
		t.Run(name, func(t *testing.T) {
			base := NewMockRoundTripper(t)
			base.EXPECT().RoundTrip(asking("/git/api/v4/projects/acme%2Ftools%2Fshop/merge_requests/42")).RunAndReturn(answering(200, mergeRequest("opened"))).Once()
			base.EXPECT().RoundTrip(asking("/git/api/v4/personal_access_tokens/self")).RunAndReturn(answering(200, `{"scopes":["api"]}`)).Once()
			base.EXPECT().RoundTrip(asking("/git/api/v4/user")).RunAndReturn(answering(200, `{"id":900}`)).Once()
			base.EXPECT().RoundTrip(asking(project + "/members/all/900")).RunAndReturn(answering(200, `{"access_level":20}`)).Once()
			base.EXPECT().RoundTrip(asking(project + "/merge_requests/42")).RunAndReturn(answering(200, mergeRequest("opened"))).Once()
			base.EXPECT().RoundTrip(asking(project + "/repository/branches/main")).RunAndReturn(answering(200, `{"commit":{"id":"`+tip+`"}}`)).Once()
			base.EXPECT().RoundTrip(asking(project + "/repository/merge_base")).RunAndReturn(answering(200, `{"id":"`+string(mergeBase)+`"}`)).Once()
			base.EXPECT().RoundTrip(asking(project + "/merge_requests/42/closes_issues")).
				RunAndReturn(answering(200, `[{"iid":6,"project_id":7,"title":"Fix `+private+`","description":"Of `+private+`.","confidential":true}]`)).Once()
			base.EXPECT().RoundTrip(asking(project + "/merge_requests/42/discussions")).
				RunAndReturn(answering(200, `[{"id":"c1","notes":[{"id":290,"body":"About `+private+`.","author":{"id":6},"internal":true}]}]`)).Once()
			if !options.IncludeConfidential {
				base.EXPECT().RoundTrip(asking(project)).RunAndReturn(answering(200, `{"visibility":"public","issues_access_level":"enabled"}`)).Once()
			}
			var log strings.Builder
			calling := serving(t, base, &log, options)

			initialized, err := calling.Initialize(context.Background(), asked)
			require.NoError(t, err)
			require.NotNil(t, initialized.Capabilities.Reads)
			assert.True(t, *initialized.Capabilities.Reads.Issues)
			read, err := calling.ReadChange(context.Background())
			require.NoError(t, err)

			assert.NotNil(t, read.Issues, "a read that was declared is empty, never left out")
			assert.NotNil(t, read.Discussion)
			answered, err := json.Marshal(read)
			require.NoError(t, err)
			assert.Equal(t, options.IncludeConfidential, strings.Contains(string(answered), private))
			assert.NotContains(t, log.String(), private)
		})
	}
}

// The answer is among Panel's own replies on the finding's thread, and changes
// nothing that the next review reads there.
func TestSession_AQuestionOnAFindingsThreadIsAnsweredThereOnce(t *testing.T) {
	ctx := context.Background()
	const mr = project + "/merge_requests/42"
	base := NewMockRoundTripper(t)
	base.EXPECT().RoundTrip(asking("/git/api/v4/projects/acme%2Ftools%2Fshop/merge_requests/42")).RunAndReturn(answering(200, mergeRequest("opened"))).Once()
	base.EXPECT().RoundTrip(asking("/git/api/v4/personal_access_tokens/self")).RunAndReturn(answering(200, `{"scopes":["api"]}`)).Once()
	base.EXPECT().RoundTrip(asking("/git/api/v4/user")).RunAndReturn(answering(200, `{"id":900}`)).Once()
	base.EXPECT().RoundTrip(asking(project + "/members/all/900")).RunAndReturn(answering(404, `{"message":"404 Not found"}`)).Once()
	base.EXPECT().RoundTrip(asking(mr)).RunAndReturn(answering(200, mergeRequest("opened"))).Times(3)
	base.EXPECT().RoundTrip(asking("/git/api/v4/users/12")).RunAndReturn(answering(200, `{"id":12,"bot":false}`)).Once()
	base.EXPECT().RoundTrip(asking(project + "/members/all/12")).RunAndReturn(answering(200, `{"access_level":30,"state":"active"}`)).Once()
	note := func(id, by int, body string) map[string]any {
		return map[string]any{"id": id, "body": body, "author": map[string]any{"id": by, "username": "jo"}, "created_at": "2026-12-30T09:00:00Z", "internal": false}
	}
	finding := note(300, 900, "Totals drift.\n\n<!-- panel:finding:f1 -->")
	finding["position"] = map[string]any{"head_sha": head, "new_path": "orders.py", "new_line": 2}
	notes := []any{finding, note(301, 12, "/panel why does it drift?")}
	base.EXPECT().RoundTrip(asking(mr + "/discussions")).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		listed, err := json.Marshal([]any{map[string]any{"id": "d1", "notes": notes}})
		require.NoError(t, err)
		return answering(200, string(listed))(r)
	}).Times(6)
	base.EXPECT().RoundTrip(mock.MatchedBy(func(r *http.Request) bool {
		return r.Method == http.MethodPost && r.URL.EscapedPath() == mr+"/discussions/d1/notes"
	})).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		var sent struct {
			Body string `json:"body"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
		notes = append(notes, note(302, 900, sent.Body))
		return answering(201, `{"id":302}`)(r)
	}).Once()
	editorsOf(base).Times(2)
	base.EXPECT().RoundTrip(asking(project + "/repository/branches/main")).RunAndReturn(answering(200, `{"commit":{"id":"`+tip+`"}}`)).Once()
	base.EXPECT().RoundTrip(asking(project + "/repository/merge_base")).RunAndReturn(answering(200, `{"id":"`+string(mergeBase)+`"}`)).Once()
	calling := serving(t, base, io.Discard, adapter.Options{})
	_, err := calling.Initialize(ctx, asked)
	require.NoError(t, err)

	read, err := calling.ReadMessage(ctx, surfacev1.ReadMessageParams{Message: "note_301"})
	require.NoError(t, err)
	assert.Equal(t, "d1", *read.Message.Thread)
	assert.True(t, read.CanWrite)
	assert.False(t, read.Answered)

	text := "It rounds twice."
	answer := surfacev1.AnswerParams{Message: "note_301", Change: change, Answer: surfacev1.MessageAnswer{Text: &text}}
	require.NoError(t, calling.Answer(ctx, answer))
	require.NoError(t, calling.Answer(ctx, answer), "a retry posts nothing")
	read, err = calling.ReadMessage(ctx, surfacev1.ReadMessageParams{Message: "note_301"})
	require.NoError(t, err)
	assert.True(t, read.Answered)

	now, err := calling.ReadChange(ctx)
	require.NoError(t, err)
	require.Len(t, now.Answers, 1)
	assert.Equal(t, "301", now.Answers[0].To)
	assert.NotContains(t, now.Answers[0].Text, "<!--")
	previous, err := calling.ReadPrevious(ctx)
	require.NoError(t, err)
	require.Len(t, previous.Threads, 1)
	assert.Nil(t, previous.Threads[0].ResolvedBy)
	assert.Equal(t, []surfacev1.Reply{{ID: "301", By: "jo", Role: surfacev1.RoleWriter, Body: "/panel why does it drift?"}}, previous.Threads[0].Replies)
}
