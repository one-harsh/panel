package gitlab

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func TestComments_AreEveryPagesOldestFirstWithoutGitLabsOwnNotes(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(reviewed + "/discussions?per_page=100")).RunAndReturn(replying(200, `[
		{"id":"d2","notes":[
			{"id":12,"body":"Ship it?","author":{"id":5,"username":"sam"},"created_at":"2026-12-20T10:02:00Z","internal":false},
			{"id":14,"body":"Not yet.","author":{"id":6,"username":"kim"},"created_at":"2026-12-20T10:04:00Z","internal":true}]},
		{"id":"d3","individual_note":true,"notes":[
			{"id":13,"body":"changed the title","author":{"id":6,"username":"kim"},"created_at":"2026-12-20T10:03:00Z","system":true,"internal":false}]}
	]`, http.Header{"Link": {`<` + reviewed + `/discussions?page=2>; rel="next"`}})).Once()
	rt.EXPECT().RoundTrip(asking(reviewed + "/discussions?page=2")).RunAndReturn(replying(200, `[
		{"id":"d1","individual_note":true,"notes":[{"id":11,"body":"Ready.","author":{"id":6,"username":"kim"},"created_at":"2026-12-20T10:01:00Z"}]}
	]`, nil)).Once()

	comments, err := client.Comments(context.Background(), "7", 42, head)

	require.NoError(t, err)
	sam, kim := Account{ID: 5, Username: "sam"}, Account{ID: 6, Username: "kim"}
	at := func(minute int) time.Time { return time.Date(2026, 12, 20, 10, minute, 0, 0, time.UTC) }
	assert.Equal(t, []Comment{
		{Comment: surfacev1.Comment{ID: "11", Author: "kim", Body: "Ready.", At: at(1)}, Note: 11, Discussion: "d1", By: kim, Internal: true},
		{Comment: surfacev1.Comment{ID: "12", Author: "sam", Body: "Ship it?", At: at(2)}, Note: 12, Discussion: "d2", By: sam},
		{Comment: surfacev1.Comment{ID: "14", Author: "kim", Body: "Not yet.", At: at(4)}, Note: 14, Discussion: "d2", By: kim, Internal: true},
	}, comments, "one GitLab does not say is open to every reader counts as internal")
}

func TestComments_OneInTheDiffIsOnLinesOnlyWhereTheyAreTheHeads(t *testing.T) {
	path, four, six := "orders.py", 4, 6
	file := &surfacev1.Anchor{Kind: surfacev1.AnchorKindFile, Path: &path}
	for name, tc := range map[string]struct {
		position string
		want     *surfacev1.Anchor
	}{
		"one line":        {`{"head_sha":"` + string(head) + `","new_path":"orders.py","new_line":6,"line_range":null}`, &surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: &path, StartLine: &six, EndLine: &six}},
		"several lines":   {`{"head_sha":"` + string(head) + `","new_path":"orders.py","new_line":6,"line_range":{"start":{"new_line":4},"end":{"new_line":6}}}`, &surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: &path, StartLine: &four, EndLine: &six}},
		"from a removed":  {`{"head_sha":"` + string(head) + `","new_path":"orders.py","new_line":6,"line_range":{"start":{"new_line":null}}}`, &surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: &path, StartLine: &six, EndLine: &six}},
		"a removed line":  {`{"head_sha":"` + string(head) + `","new_path":"orders.py","old_line":6,"new_line":null}`, file},
		"an earlier push": {`{"head_sha":"` + tip + `","new_path":"orders.py","new_line":6}`, file},
	} {
		t.Run(name, func(t *testing.T) {
			client, rt := reaching(t)
			rt.EXPECT().RoundTrip(asking(reviewed + "/discussions?per_page=100")).RunAndReturn(replying(200, `[{"id":"d1","notes":[{"id":1,"position":`+tc.position+`}]}]`, nil)).Once()

			comments, err := client.Comments(context.Background(), "7", 42, head)

			require.NoError(t, err)
			require.Len(t, comments, 1)
			assert.Equal(t, tc.want, comments[0].Anchor)
			assert.Equal(t, "d1", *comments[0].Thread)
		})
	}
}

func TestComments_AReplyInAThreadOnTheDiffIsOnItsLines(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(reviewed + "/discussions?per_page=100")).RunAndReturn(replying(200, `[{"id":"d1","notes":[
		{"id":1,"body":"Rounds twice.","position":{"head_sha":"`+string(head)+`","new_path":"orders.py","new_line":6}},
		{"id":2,"body":"It rounds once."}]}]`, nil)).Once()

	comments, err := client.Comments(context.Background(), "7", 42, head)

	require.NoError(t, err)
	require.Len(t, comments, 2)
	path, six := "orders.py", 6
	for _, comment := range comments {
		assert.Equal(t, "d1", *comment.Thread, comment.ID)
		assert.Equal(t, &surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: &path, StartLine: &six, EndLine: &six}, comment.Anchor, comment.ID)
	}
}
