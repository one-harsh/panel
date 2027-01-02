package gitlab

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReactWithEyes_ReactsOnceForEachUser(t *testing.T) {
	const reactions = mergeRequest42 + "/award_emoji"
	for given, reacts := range map[string]bool{
		`[]`: true,
		`[{"name":"eyes","user":{"id":5}},{"name":"thumbsup","user":{"id":900}}]`: true,
		`[{"name":"eyes","user":{"id":900}}]`:                                     false,
	} {
		client, rt := reaching(t)
		rt.EXPECT().RoundTrip(asking(reactions + "?per_page=100")).RunAndReturn(replying(200, given, nil)).Once()
		if reacts {
			rt.EXPECT().RoundTrip(sending(t, http.MethodPost, reactions, `{"name":"eyes"}`)).RunAndReturn(replying(201, `{}`, nil)).Once()
		}

		require.NoError(t, client.ReactWithEyes(context.Background(), "7", 42, 900), given)
	}
}

func TestReactToCommentWithEyes_ReactsToThatComment(t *testing.T) {
	const reactions = mergeRequest42 + "/notes/3312/award_emoji"
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(reactions + "?per_page=100")).RunAndReturn(replying(200, `[]`, nil)).Once()
	rt.EXPECT().RoundTrip(sending(t, http.MethodPost, reactions, `{"name":"eyes"}`)).RunAndReturn(replying(201, `{}`, nil)).Once()

	require.NoError(t, client.ReactToCommentWithEyes(context.Background(), "7", 42, 3312, 900))
}
