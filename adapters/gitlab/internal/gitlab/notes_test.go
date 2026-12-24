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

const notes = projects + "7/merge_requests/42/notes"

func TestCommentsBy_AreTheAuthorsOwnFromEveryPage(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(notes + "?activity_filter=only_comments&per_page=100")).RunAndReturn(replying(200,
		`[{"id":3,"body":"Mine.","author":{"id":900}},{"id":2,"body":"Another's.","author":{"id":12}}]`,
		http.Header{"Link": {`<` + notes + `?page=2>; rel="next"`}})).Once()
	rt.EXPECT().RoundTrip(asking(notes + "?page=2")).RunAndReturn(replying(200, `[{"id":1,"body":"Mine, earlier.","author":{"id":900}}]`, nil)).Once()

	got, err := client.CommentsBy(context.Background(), "7", 42, 900)

	require.NoError(t, err)
	assert.Equal(t, []string{"Mine.", "Mine, earlier."}, got)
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
