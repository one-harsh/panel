package contract_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/gitlab/internal/adapter"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// What GitLab holds of Panel's actions on the merge request.
type acted struct {
	Approved  bool
	Requested bool
	Check     string
}

func TestSession_EachReviewReplacesWhatTheLastOneDid(t *testing.T) {
	ctx := context.Background()
	const mr = project + "/merge_requests/42"
	var now acted
	var discussions []any
	base := NewMockRoundTripper(t)
	editorsOf(base).Maybe()
	base.EXPECT().RoundTrip(mock.Anything).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		sent, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		switch asked := r.Method + " " + r.URL.EscapedPath(); asked {
		case "GET /git/api/v4/projects/acme%2Ftools%2Fshop/merge_requests/42", "GET " + mr:
			return answering(200, strings.Replace(mergeRequest("opened"), `"project_id":7`, `"project_id":7,"source_project_id":7,"source_branch":"rounding"`, 1))(r)
		case "GET /git/api/v4/personal_access_tokens/self":
			return answering(200, `{"scopes":["api"]}`)(r)
		case "GET /git/api/v4/user":
			return answering(200, `{"id":900}`)(r)
		case "GET " + project + "/members/all/900":
			return answering(200, `{"access_level":30}`)(r)
		case "GET " + mr + "/approvals":
			return answering(200, fmt.Sprintf(`{"approvals_required":1,"user_has_approved":%t,"user_can_approve":%t}`, now.Approved, !now.Approved))(r)
		case "POST " + mr + "/approve":
			assert.JSONEq(t, `{"sha":"`+string(head)+`"}`, string(sent))
			// GitLab lifts the approver's own request for changes.
			now.Approved, now.Requested = true, false
			return answering(201, `{}`)(r)
		case "POST " + mr + "/unapprove":
			now.Approved = false
			return answering(201, `{}`)(r)
		case "GET " + project + "/repository/commits/" + string(head) + "/statuses":
			return answering(200, `[{"id":1,"status":"`+now.Check+`","author":{"id":900}}]`)(r)
		case "POST " + project + "/statuses/" + string(head):
			var status struct {
				State string `json:"state"`
			}
			require.NoError(t, json.Unmarshal(sent, &status))
			now.Check = status.State
			return answering(201, `{}`)(r)
		case "GET " + mr + "/draft_notes":
			return answering(200, `[]`)(r)
		case "GET " + mr + "/discussions":
			listed, err := json.Marshal(discussions)
			require.NoError(t, err)
			return answering(200, string(listed))(r)
		case "POST " + mr + "/notes":
			var note struct {
				Body string `json:"body"`
			}
			require.NoError(t, json.Unmarshal(sent, &note))
			id := 300 + len(discussions)
			discussions = append(discussions, map[string]any{"id": fmt.Sprintf("d%d", id),
				"notes": []any{map[string]any{"id": id, "body": note.Body, "author": map[string]any{"id": 900}}}})
			return answering(201, `{}`)(r)
		case "POST /git/api/graphql":
			switch asked := string(sent); {
			case strings.Contains(asked, "mergeabilityChecks"):
				return answering(200, `{"data":{"project":{"mergeRequest":{"mergeabilityChecks":[{"identifier":"REQUESTED_CHANGES","status":"SUCCESS"}]}}}}`)(r)
			case strings.Contains(asked, "changeRequesters"):
				by := ""
				if now.Requested {
					by = `{"id":"gid://gitlab/User/900"}`
				}
				return answering(200, `{"data":{"project":{"mergeRequest":{"changeRequesters":{"nodes":[`+by+`]}}}}}`)(r)
			case strings.Contains(asked, "mergeRequestRequestChanges"):
				now.Requested, now.Approved = true, false
				return answering(200, `{"data":{"result":{"errors":[]}}}`)(r)
			case strings.Contains(asked, "mergeRequestDestroyRequestedChanges"):
				now.Requested = false
				return answering(200, `{"data":{"result":{"errors":[]}}}`)(r)
			}
			require.Fail(t, "an unexpected query", string(sent))
		default:
			require.Fail(t, "an unexpected request", asked)
		}
		return nil, nil
	})

	for _, each := range []struct {
		key     string
		outcome surfacev1.Outcome
		actions surfacev1.Actions
		want    acted
	}{
		{"first", surfacev1.OutcomeBlocked, surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesSet, Check: surfacev1.ActionsCheckFailure}, acted{Requested: true, Check: "failed"}},
		{"second", surfacev1.OutcomeApprovableClean, surfacev1.Actions{Approve: true, RequestChanges: surfacev1.ActionsRequestChangesWithdraw, Check: surfacev1.ActionsCheckSuccess}, acted{Approved: true, Check: "success"}},
		{"third", surfacev1.OutcomeNeedsAPerson, surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesWithdraw, Check: surfacev1.ActionsCheckNone}, acted{Check: "success"}},
		{"fourth", surfacev1.OutcomeBlocked, surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesSet, Check: surfacev1.ActionsCheckFailure}, acted{Requested: true, Check: "failed"}},
		{"fifth", surfacev1.OutcomeNeedsAPerson, surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesWithdraw, Check: surfacev1.ActionsCheckNone}, acted{Check: "success"}},
	} {
		calling := serving(t, base, io.Discard, adapter.Options{})
		started, err := calling.Initialize(ctx, asked)
		require.NoError(t, err, each.key)
		assert.True(t, *started.Capabilities.Actions.Approve, each.key)
		assert.True(t, *started.Capabilities.Actions.RequestChanges, each.key)
		reviewed := review
		reviewed.Verdict = surfacev1.Verdict{Outcome: each.outcome, Holds: []surfacev1.Outcome{each.outcome}}

		_, err = calling.Publish(ctx, surfacev1.PublishParams{Key: each.key, Change: change, Review: reviewed, Actions: each.actions})

		require.NoError(t, err, each.key)
		assert.Equal(t, each.want, now, each.key)
	}
}
