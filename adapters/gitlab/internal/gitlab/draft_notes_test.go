package gitlab

import (
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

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

func TestAddDraft_IsPlacedOnTheFileAsTheDiffHasIt(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(sending(t, http.MethodPost, drafts, `{"note":"Drifts.","position":{"base_sha":"ba5e","start_sha":"57a7","head_sha":"4ead",`+
		`"old_path":"order.py","new_path":"orders.py","position_type":"file"}}`)).RunAndReturn(replying(201, `{"id":5}`, nil)).Once()

	assert.NoError(t, client.AddDraft(context.Background(), "7", 42, "Drifts.", diffOf(t).Files["orders.py"]))
}

func TestDrafts_AreListedDeletedAndPublished(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(drafts + "?per_page=100")).RunAndReturn(replying(200, `[{"id":5,"author_id":900,"note":"Drifts.","position":null}]`, nil)).Once()
	rt.EXPECT().RoundTrip(mock.MatchedBy(func(r *http.Request) bool {
		return r.Method == http.MethodDelete && r.URL.String() == drafts+"/5" && r.Header.Get("PRIVATE-TOKEN") == token
	})).RunAndReturn(replying(204, "", nil)).Once()
	rt.EXPECT().RoundTrip(sending(t, http.MethodPost, drafts+"/bulk_publish", `{"note":"Blocked"}`)).RunAndReturn(replying(204, "", nil)).Once()
	rt.EXPECT().RoundTrip(sending(t, http.MethodPost, drafts+"/bulk_publish", `{"note":"Again"}`)).RunAndReturn(replying(500, "", nil)).Once()

	got, err := client.Drafts(context.Background(), "7", 42)
	require.NoError(t, err)
	assert.Equal(t, []Draft{{ID: 5, Body: "Drifts."}}, got)
	assert.NoError(t, client.DeleteDraft(context.Background(), "7", 42, 5))
	assert.NoError(t, client.PublishDrafts(context.Background(), "7", 42, "Blocked"))
	assert.True(t, surfacev1.Retryable(client.PublishDrafts(context.Background(), "7", 42, "Again")))
}
