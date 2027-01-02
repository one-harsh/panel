package gitlab

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const (
	reviewed = projects + "7/merge_requests/42"
	notes    = reviewed + "/notes"
)

func TestDiscussionsBy_AreThoseTheAuthorBeganFromEveryPage(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(reviewed + "/discussions?per_page=100")).RunAndReturn(replying(200,
		`[{"id":"d1","notes":[{"id":3,"body":"Mine.","resolved":true,"author":{"id":900}},{"id":4,"body":"A reply.","author":{"id":12,"username":"jo"}},{"id":9,"body":"changed this line in version 2 of the diff","system":true,"author":{"id":12}},{"id":8,"body":"My answer.","author":{"id":900}}]},
		  {"id":"d2","notes":[{"id":5,"body":"Another's.","author":{"id":12}},{"id":6,"body":"My reply.","author":{"id":900}}]}]`,
		http.Header{"Link": {`<` + reviewed + `/discussions?page=2>; rel="next"`}})).Once()
	rt.EXPECT().RoundTrip(asking(reviewed + "/discussions?page=2")).RunAndReturn(replying(200,
		`[{"id":"d3","individual_note":true,"notes":[{"id":7,"body":"Mine alone.","author":{"id":900}}]},{"id":"d4","notes":[{"id":10,"body":"approved this","system":true,"author":{"id":900}}]}]`, nil)).Once()
	author, jo := `{"id":"gid://gitlab/User/900"}`, `{"id":"gid://gitlab/User/12"}`
	rt.EXPECT().RoundTrip(sending(t, http.MethodPost, instance+"/api/graphql", editorsAsked(t, nil))).RunAndReturn(replying(200, editorsListed(
		`{"id":"gid://gitlab/DiffNote/3","author":`+author+`,"lastEditedBy":`+author+`},{"id":"gid://gitlab/Note/5","author":`+jo+`,"lastEditedBy":null}`, true), nil)).Once()
	rt.EXPECT().RoundTrip(sending(t, http.MethodPost, instance+"/api/graphql", editorsAsked(t, "c1"))).RunAndReturn(replying(200, editorsListed(
		`{"id":"gid://gitlab/Note/7","author":`+author+`,"lastEditedBy":`+jo+`}`, false), nil)).Once()

	got, err := client.DiscussionsBy(context.Background(), "7", 42, 900)

	require.NoError(t, err)
	assert.Equal(t, []Discussion{{ID: "d1", Note: 3, Body: "Mine.", Replies: []string{"My answer."}, Answers: []Answer{{ID: "4", By: Account{ID: 12, Username: "jo"}, Body: "A reply."}}, Resolved: true}, {ID: "d3", Note: 7, Body: "Mine alone.", Edited: true}}, got)
}

func editorsAsked(t *testing.T, after any) string {
	t.Helper()
	asked, err := json.Marshal(map[string]any{"query": editors, "variables": map[string]any{"project": "gid://gitlab/Project/7", "iid": "42", "after": after}})
	require.NoError(t, err)
	return string(asked)
}

func editorsListed(notes string, more bool) string {
	return fmt.Sprintf(`{"data":{"projects":{"nodes":[{"mergeRequest":{"notes":{"nodes":[%s],"pageInfo":{"hasNextPage":%t,"endCursor":"c1"}}}}]}}}`, notes, more)
}

func TestDiscussionsBy_AreAnErrorWhenGitLabDoesNotSayWhoEditedThem(t *testing.T) {
	for _, answer := range []responder{replying(200, `{"data":{"projects":{"nodes":[]}}}`, nil), replying(200, editorsListed("", false), nil), replying(502, ``, nil)} {
		client, rt := reaching(t)
		rt.EXPECT().RoundTrip(asking(reviewed + "/discussions?per_page=100")).RunAndReturn(replying(200, `[{"id":"d1","notes":[{"id":3,"author":{"id":900}}]}]`, nil)).Once()
		rt.EXPECT().RoundTrip(sending(t, http.MethodPost, instance+"/api/graphql", editorsAsked(t, nil))).RunAndReturn(answer).Once()

		_, err := client.DiscussionsBy(context.Background(), "7", 42, 900)

		assert.ErrorAs(t, err, new(*surfacev1.CouldNotRead))
	}
}

func TestReply_GoesOnTheThread(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(sending(t, http.MethodPost, reviewed+"/discussions/d1/notes", `{"body":"Edited."}`)).RunAndReturn(replying(201, `{"id":9}`, nil)).Once()

	require.NoError(t, client.Reply(context.Background(), "7", 42, "d1", "Edited."))
}

func TestDiscussionsBy_NamesWhoResolvedAThreadUnlessGitLabDidAfterAPush(t *testing.T) {
	jo := Account{ID: 12, Username: "jo"}
	for name, tc := range map[string]struct {
		later string
		want  Account
	}{
		"nothing after":              {``, jo},
		"a push":                     {`{"system":true,"body":"changed this line in version 2 of the diff","created_at":"2026-12-20T10:00:01.250Z","author":{"id":12}}`, Account{}},
		"by hand, just after a push": {`{"system":true,"body":"changed this line in version 2 of the diff","created_at":"2026-12-20T09:59:50.000Z","author":{"id":12}}`, jo},
		"by hand, long before one":   {`{"system":true,"body":"changed this line in version 2 of the diff","created_at":"2026-12-20T11:00:00.000Z","author":{"id":12}}`, jo},
		"another's push":             {`{"system":true,"body":"changed this line in version 2 of the diff","created_at":"2026-12-20T10:00:01.250Z","author":{"id":13}}`, jo},
		"a reply":                    {`{"body":"Fine as it is.","created_at":"2026-12-20T10:00:01.250Z","author":{"id":12}}`, jo},
		"by opening an issue":        {`{"system":true,"body":"created #7 to continue this discussion","created_at":"2026-12-20T10:00:01.250Z","author":{"id":12}}`, jo},
	} {
		t.Run(name, func(t *testing.T) {
			client, rt := reaching(t)
			notes := `{"id":3,"author":{"id":900},"resolved":true,"resolved_by":{"id":12,"username":"jo"},"resolved_at":"2026-12-20T10:00:01.000Z"}`
			if tc.later != "" {
				notes += "," + tc.later
			}
			rt.EXPECT().RoundTrip(asking(reviewed + "/discussions?per_page=100")).RunAndReturn(replying(200, `[{"id":"d1","notes":[`+notes+`]}]`, nil)).Once()
			rt.EXPECT().RoundTrip(sending(t, http.MethodPost, instance+"/api/graphql", editorsAsked(t, nil))).RunAndReturn(replying(200, editorsListed(`{"id":"gid://gitlab/Note/3","author":{"id":"gid://gitlab/User/900"},"lastEditedBy":null}`, false), nil)).Once()

			got, err := client.DiscussionsBy(context.Background(), "7", 42, 900)

			require.NoError(t, err)
			require.Len(t, got, 1)
			assert.True(t, got[0].Resolved)
			assert.Equal(t, tc.want, got[0].ResolvedBy)
		})
	}
}

func TestUneditedByOthers_TakesOnlyACommentThatGitLabShowsNobodyElseWroteOrEdited(t *testing.T) {
	const own, others, ghost = `{"id":"gid://gitlab/User/900"}`, `{"id":"gid://gitlab/User/12"}`, `{"id":"gid://gitlab/User/5"}`
	note := func(author, editor string) string {
		return `{"data":{"note":{"body":"Mine.","author":` + author + `,"lastEditedBy":` + editor + `}}}`
	}
	for what, tc := range map[string]struct {
		answer string
		want   bool
	}{
		"never edited":                      {note(own, `null`), true},
		"edited by its author":              {note(own, own), true},
		"edited by someone else":            {note(own, others), false},
		"edited by a deleted account":       {note(own, ghost), false},
		"written by someone else":           {note(others, `null`), false},
		"users the token's user cannot see": {note(`null`, `null`), false},
		"deleted":                           {`{"data":{"note":null}}`, false},
	} {
		t.Run(what, func(t *testing.T) {
			client, rt := reaching(t)
			rt.EXPECT().RoundTrip(sending(t, http.MethodPost, instance+"/api/graphql",
				`{"query":"query($id: NoteID!) { note(id: $id) { body author { id } lastEditedBy { id } } }","variables":{"id":"gid://gitlab/Note/301"}}`)).
				RunAndReturn(replying(200, tc.answer, nil)).Once()

			body, unedited, err := client.UneditedByOthers(context.Background(), 301, 900)

			require.NoError(t, err)
			assert.Equal(t, tc.want, unedited)
			assert.Equal(t, tc.want, body == "Mine.")
		})
	}
}

func TestUneditedByOthers_AFailureIsNeverAnAnswer(t *testing.T) {
	for _, answer := range []responder{
		replying(200, `{"data":{"note":null},"errors":[{"message":"Field 'note' doesn't exist"}]}`, nil),
		replying(200, `{}`, nil),
		replying(502, ``, nil),
	} {
		client, rt := reaching(t)
		rt.EXPECT().RoundTrip(mock.Anything).RunAndReturn(answer).Once()

		_, _, err := client.UneditedByOthers(context.Background(), 301, 900)

		assert.ErrorAs(t, err, new(*surfacev1.CouldNotRead))
	}
}

func commenting(t *testing.T, answer responder) error {
	t.Helper()
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(mock.MatchedBy(func(r *http.Request) bool {
		var sent map[string]string
		return r.Method == http.MethodPost && r.URL.String() == notes && r.Header.Get("PRIVATE-TOKEN") == token &&
			r.Header.Get("Content-Type") == "application/json" &&
			json.NewDecoder(r.Body).Decode(&sent) == nil && sent["body"] == "# Blocked\n\n<b>" && len(sent) == 1
	})).RunAndReturn(answer).Once()
	return client.Comment(context.Background(), "7", 42, "# Blocked\n\n<b>")
}

func TestComment_IsPostedAsGivenAndAFailureIsNeverSuccess(t *testing.T) {
	require.NoError(t, commenting(t, replying(201, `{"id":301}`, nil)))

	var refused *surfacev1.NotPermitted
	assert.ErrorAs(t, commenting(t, replying(403, `{"message":"403 Forbidden"}`, nil)), &refused)
	assert.True(t, surfacev1.Retryable(commenting(t, replying(429, ``, nil))))

	var failed *surfacev1.CouldNotPublish
	assert.ErrorAs(t, commenting(t, replying(202, `{"commands_changes":{}}`, nil)), &failed, "GitLab ran it as commands")
}

func TestResolve_ResolvesTheWholeThread(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(sending(t, http.MethodPut, reviewed+"/discussions/d1", `{"resolved":true}`)).RunAndReturn(replying(200, `{"id":"d1"}`, nil)).Once()

	assert.NoError(t, client.Resolve(context.Background(), "7", 42, "d1"))
}

func TestUnresolve_OpensTheWholeThreadAgain(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(sending(t, http.MethodPut, reviewed+"/discussions/d1", `{"resolved":false}`)).RunAndReturn(replying(200, `{"id":"d1"}`, nil)).Once()

	assert.NoError(t, client.Unresolve(context.Background(), "7", 42, "d1"))
}

func TestEditComment_ReplacesWhatThatCommentSays(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(sending(t, http.MethodPut, notes+"/301", `{"body":"# Needs a person"}`)).RunAndReturn(replying(200, `{"id":301}`, nil)).Once()
	rt.EXPECT().RoundTrip(mock.Anything).RunAndReturn(replying(500, "", nil)).Once()

	require.NoError(t, client.EditComment(context.Background(), "7", 42, 301, "# Needs a person"))
	assert.True(t, surfacev1.Retryable(client.EditComment(context.Background(), "7", 42, 301, "# Blocked")))
}
