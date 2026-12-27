package gitlab

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/internal/lines"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const drafts = reviewed + "/draft_notes"

func sending(t *testing.T, method, target, body string) any {
	t.Helper()
	return mock.MatchedBy(func(r *http.Request) bool {
		if r.Method != method || r.URL.String() != target || r.Header.Get("PRIVATE-TOKEN") != token || r.Header.Get("Content-Type") != "application/json" {
			return false
		}
		// Each expectation is compared in turn, so the body is not used up.
		again, err := r.GetBody()
		require.NoError(t, err)
		sent, err := io.ReadAll(again)
		return err == nil && string(sent) == body
	})
}

func TestAddDraft_IsPlacedByTheLinesNumbersBeforeAndAfterTheChange(t *testing.T) {
	const (
		refs = `"position":{"base_sha":"ba5e","start_sha":"57a7","head_sha":"4ead",`
		on   = refs + `"old_path":"order.py","new_path":"orders.py",`
		// The SHA-1 of orders.py.
		name = "a3d84ab9cd8c8c8b0cc0d28adddb49110f9138c3"
	)
	files := diffOf(t).Files
	for what, tc := range map[string]struct {
		spot Spot
		want string
	}{
		"an added line":         {Spot{File: files["orders.py"], Lines: lines.Range{Start: 4, End: 4}}, on + `"position_type":"text","new_line":4}`},
		"an unchanged line":     {Spot{File: files["orders.py"], Lines: lines.Range{Start: 6, End: 6}}, on + `"position_type":"text","old_line":5,"new_line":6}`},
		"lines, the first kept": {Spot{File: files["orders.py"], Lines: lines.Range{Start: 3, End: 5}}, on + `"position_type":"text","new_line":5,"line_range":{"start":{"line_code":"` + name + `_3_3","old_line":3,"new_line":3},"end":{"line_code":"` + name + `_5_5","type":"new","new_line":5}}}`},
		"added lines":           {Spot{File: files["orders.py"], Lines: lines.Range{Start: 4, End: 5}}, on + `"position_type":"text","new_line":5,"line_range":{"start":{"line_code":"` + name + `_5_4","type":"new","new_line":4},"end":{"line_code":"` + name + `_5_5","type":"new","new_line":5}}}`},
		"a later block's line":  {Spot{File: files["orders.py"], Lines: lines.Range{Start: 22, End: 22}}, on + `"position_type":"text","old_line":21,"new_line":22}`},
		"a file":                {Spot{File: files["huge.py"]}, refs + `"old_path":"huge.py","new_path":"huge.py","position_type":"file"}`},
	} {
		t.Run(what, func(t *testing.T) {
			client, rt := reaching(t)
			rt.EXPECT().RoundTrip(sending(t, http.MethodPost, drafts, `{"note":"Drifts.",`+tc.want+`}`)).RunAndReturn(replying(201, `{"id":5}`, nil)).Once()

			assert.NoError(t, client.AddDraft(context.Background(), "7", 42, "Drifts.", tc.spot))
		})
	}
}

func TestAddReply_LeavesTheThreadResolvedOrOpenAsAsked(t *testing.T) {
	client, rt := reaching(t)
	for _, resolve := range []bool{true, false} {
		rt.EXPECT().RoundTrip(sending(t, http.MethodPost, drafts, fmt.Sprintf(`{"note":"Fixed.","in_reply_to_discussion_id":"d1","resolve_discussion":%t}`, resolve))).
			RunAndReturn(replying(201, `{"id":5}`, nil)).Once()
		assert.NoError(t, client.AddReply(context.Background(), "7", 42, "d1", "Fixed.", resolve))
	}
}

func TestDrafts_AreListedDeletedAndPublished(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(drafts + "?per_page=100")).RunAndReturn(replying(200, `[{"id":5,"author_id":900,"note":"Drifts.","position":null}]`, nil)).Once()
	rt.EXPECT().RoundTrip(mock.MatchedBy(func(r *http.Request) bool {
		return r.Method == http.MethodDelete && r.URL.String() == drafts+"/5" && r.Header.Get("PRIVATE-TOKEN") == token
	})).RunAndReturn(replying(204, "", nil)).Once()
	rt.EXPECT().RoundTrip(sending(t, http.MethodPost, drafts+"/bulk_publish", `{"note":"Blocked"}`)).RunAndReturn(replying(204, "", nil)).Once()
	rt.EXPECT().RoundTrip(sending(t, http.MethodPost, drafts+"/bulk_publish", `{"note":"Again"}`)).RunAndReturn(replying(500, "", nil)).Once()
	rt.EXPECT().RoundTrip(sending(t, http.MethodPost, drafts+"/bulk_publish", `{}`)).RunAndReturn(replying(204, "", nil)).Once()

	got, err := client.Drafts(context.Background(), "7", 42)
	require.NoError(t, err)
	assert.Equal(t, []Draft{{ID: 5, Body: "Drifts."}}, got)
	assert.NoError(t, client.DeleteDraft(context.Background(), "7", 42, 5))
	assert.NoError(t, client.PublishDrafts(context.Background(), "7", 42, "Blocked"))
	assert.True(t, surfacev1.Retryable(client.PublishDrafts(context.Background(), "7", 42, "Again")))
	assert.NoError(t, client.PublishDrafts(context.Background(), "7", 42, ""), "with no summary")
}
