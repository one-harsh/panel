package scenarios

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/review"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// Three reviews of one change: a lens blocks it, a reply withdraws the finding
// and leaves a smaller issue, and the next review re-checks that issue.
func TestSurface_WhatRemainsOfAWithdrawnBlockerIsAnOpenAdvisoryFromThenOn(t *testing.T) {
	fixture, settingsPath, _ := onTheHost(t)
	record, threads := result(`{}`), `{"threads":[]}`
	reviewed := func(script integration_test.Script) (review.Artifact, map[string]any, *integration_test.Model) {
		change := changeOn(fixture)
		h := hostAnswering(t, map[string]answer{
			surfacev1.MethodInitialize:   result(`{"version":"1.0-draft","capabilities":` + keepsThreads + `}`),
			surfacev1.MethodReadChange:   readChange(change),
			surfacev1.MethodReadRecord:   record,
			surfacev1.MethodReadPrevious: result(threads),
			surfacev1.MethodStillStands:  stands(change),
			surfacev1.MethodPublish:      result(`{"threads":[]}`),
		})
		m := integration_test.NewModel(t, script)
		path := filepath.Join(t.TempDir(), "review.json")
		code, _, stderr := reviewOnHost(t, settingsPath, m.Provider, h, "--artifact", path)
		require.Equal(t, 0, code, stderr)
		sent := h.sent("publish")[0]
		record = kept(sent["record"].(string))
		return writtenArtifact(t, path), sent["review"].(map[string]any), m
	}

	first, _, _ := reviewed(integration_test.Script{Lens: func(lens review.Lens, _ review.PartitionID, _ integration_test.Turn) inference.Response {
		if lens == review.LensCorrectness {
			return found("blocking", "app/orders.py", 1, 3)
		}
		return integration_test.Call("finish", `{}`)
	}})
	require.Equal(t, review.OutcomeBlocked, first.Verdict.Outcome)
	blocker := first.Findings[0]

	fixture.Write("NOTES.md", "Callers round.\n")
	fixture.Commit("Say who rounds")
	threads = `{"threads":[{"thread":"T1","finding":"` + string(blocker.ID) + `","replies":[{"id":"2208","by":"jo","role":"writer","body":"The caller rounds."}]}]}`
	second, published, _ := reviewed(integration_test.Script{Recheck: func(_ review.Lens, turn integration_test.Turn) inference.Response {
		if turn.Number == 1 {
			return integration_test.Call("read_file", `{"path":"app/orders.py"}`)
		}
		return integration_test.Calls(
			integration_test.ToolCall("a", "recheck_finding", `{"id":"`+string(blocker.ID)+`","result":"withdrawn","reason":"The caller rounds.",`+
				`"citations":[{"path":"app/orders.py","start_line":1,"end_line":3}],"remains":{"problem":"amount does not say its unit.","impact":"A reader guesses.",`+
				`"remedy":"Name the unit.","citations":[{"path":"app/orders.py","start_line":2,"end_line":2}]}}`),
			integration_test.ToolCall("d", "finish", `{}`))
	}})

	head := second.Change.Standing.Head
	require.Len(t, second.Findings, 2)
	assert.Equal(t, &review.Closure{Cause: review.ClosureWithdrawn, By: "Panel", At: head}, second.Findings[0].Closure)
	left := second.Findings[1]
	assert.NotEqual(t, blocker.ID[:7], left.ID[:7], "its id is of the review that raised it")
	assert.Equal(t, review.Finding{
		ID: left.ID, Lens: review.LensCorrectness, Severity: review.SeverityAdvisory,
		Anchor:    review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 2, EndLine: 2},
		Substance: review.Substance{Problem: "amount does not say its unit.", Impact: "A reader guesses.", Remedy: "Name the unit."},
		Citations: []review.CodeRef{{Path: "app/orders.py", StartLine: 2, EndLine: 2}}, RemainsOf: blocker.ID, RaisedAt: head,
	}, left)
	assert.Equal(t, review.OutcomeApprovableWithAdvisories, second.Verdict.Outcome)
	require.Len(t, published["findings"], 1)
	open := published["findings"].([]any)[0].(map[string]any)
	assert.Equal(t, []any{string(left.ID), "advisory", string(blocker.ID)}, []any{open["id"], open["severity"], open["remains_of"]})
	closed := published["closed"].([]any)[0].(map[string]any)
	assert.Equal(t, []any{string(blocker.ID), "withdrawn"}, []any{closed["id"], closed["cause"]})

	fixture.Write("NOTES.md", "Callers round once.\n")
	fixture.Commit("Say they round once")
	third, published, m := reviewed(integration_test.Script{})

	require.Len(t, third.Findings, 2)
	assert.Equal(t, second.Findings[0], third.Findings[0], "the withdrawn finding is not re-checked")
	placed := stillHolding(left, string(third.Change.Standing.Head))
	placed.PlacedAt = third.Change.Standing.Head
	assert.Equal(t, placed, third.Findings[1], "git places it at the head, where nothing moved it")
	assert.Contains(t, m.Requests(integration_test.RecheckTask(review.LensCorrectness))[0].Opening[1].Text, "\n"+string(left.ID)+" (correctness, advisory)")
	assert.Equal(t, string(blocker.ID), published["findings"].([]any)[0].(map[string]any)["remains_of"])
}
