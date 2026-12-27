package gitlab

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

const (
	reviewed = projects + "7/merge_requests/42"
	notes    = reviewed + "/notes"
)

func TestDiscussionsBy_AreThoseTheAuthorBeganFromEveryPage(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(reviewed + "/discussions?per_page=100")).RunAndReturn(replying(200,
		`[{"id":"d1","notes":[{"id":3,"body":"Mine.","resolved":true,"author":{"id":900}},{"id":4,"body":"A reply.","author":{"id":12}},{"id":8,"body":"My answer.","author":{"id":900}}]},
		  {"id":"d2","notes":[{"id":5,"body":"Another's.","author":{"id":12}},{"id":6,"body":"My reply.","author":{"id":900}}]}]`,
		http.Header{"Link": {`<` + reviewed + `/discussions?page=2>; rel="next"`}})).Once()
	rt.EXPECT().RoundTrip(asking(reviewed + "/discussions?page=2")).RunAndReturn(replying(200,
		`[{"id":"d3","individual_note":true,"notes":[{"id":7,"body":"Mine alone.","author":{"id":900}}]}]`, nil)).Once()

	got, err := client.DiscussionsBy(context.Background(), "7", 42, 900)

	require.NoError(t, err)
	assert.Equal(t, []Discussion{{ID: "d1", Note: 3, Body: "Mine.", Replies: []string{"My answer."}, Resolved: true}, {ID: "d3", Note: 7, Body: "Mine alone."}}, got)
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

func TestEditComment_ReplacesWhatThatCommentSays(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(sending(t, http.MethodPut, notes+"/301", `{"body":"# Needs a person"}`)).RunAndReturn(replying(200, `{"id":301}`, nil)).Once()
	rt.EXPECT().RoundTrip(mock.Anything).RunAndReturn(replying(500, "", nil)).Once()

	require.NoError(t, client.EditComment(context.Background(), "7", 42, 301, "# Needs a person"))
	assert.True(t, surfacev1.Retryable(client.EditComment(context.Background(), "7", 42, 301, "# Blocked")))
}
