package scenarios

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/review"
)

// The feature branch, reviewed with the correctness lens raising the unrounded
// amount as a blocker, and moved on since by a commit that rounds it. The
// first review's artifact is at the path returned.
func blockedThenFixed(t *testing.T) (*integration_test.Repository, review.Finding, string) {
	t.Helper()
	fixture := featureBranch(t)
	first, _ := reviewLarge(t, fixture, integration_test.NewModel(t, integration_test.Script{Lens: func(lens review.Lens, _ review.PartitionID, _ integration_test.Turn) inference.Response {
		if lens == review.LensCorrectness {
			return found("blocking", "app/orders.py", 1, 3)
		}
		return integration_test.Call("finish", `{}`)
	}}))
	require.Equal(t, review.OutcomeBlocked, first.Verdict.Outcome)
	require.Len(t, first.Findings, 1)
	encoded, err := json.Marshal(first)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "first.json")
	require.NoError(t, os.WriteFile(path, encoded, 0o600))
	fixture.Write("app/orders.py", "def total(price, quantity):\n    amount = round(price * quantity, 2)\n    return amount\n")
	fixture.Commit("Round the amount")
	return fixture, first.Findings[0], path
}

// A re-check that reads the fix, then calls the finding fixed.
func findsFixed(finding review.Finding) func(integration_test.Turn) inference.Response {
	return func(turn integration_test.Turn) inference.Response {
		if turn.Number == 1 {
			return integration_test.Call("read_file", `{"path":"app/orders.py"}`)
		}
		return integration_test.Rechecked(turn, map[review.FindingID]review.CodeRef{finding.ID: {Path: "app/orders.py", StartLine: 1, EndLine: 3}})
	}
}

func isFixed(lens review.Lens, at review.Revision) review.Recheck {
	return review.Recheck{Lens: lens, Result: review.RecheckFixed, Reason: "The code no longer does it.",
		Citations: []review.CodeRef{{Path: "app/orders.py", StartLine: 1, EndLine: 3}}, At: at}
}

// What a finding's lens answers is recorded on it, and an answer of fixed
// leaves it open and the change blocked. The re-check starts with the bytes the
// partition's lenses start with.
func TestRecheck_WhatALensAnswersIsRecordedAndTheFindingStaysOpen(t *testing.T) {
	fixture, blocker, firstPath := blockedThenFixed(t)
	m := integration_test.NewModel(t, integration_test.Script{Recheck: func(_ review.Lens, turn integration_test.Turn) inference.Response { return findsFixed(blocker)(turn) }})

	second, published := reviewLarge(t, fixture, m, "--previous", firstPath)

	answered := blocker
	answered.Rechecks = []review.Recheck{isFixed(review.LensCorrectness, second.Change.Standing.Head)}
	assert.Equal(t, []review.Finding{answered}, second.Findings)
	assert.Equal(t, review.OutcomeBlocked, second.Verdict.Outcome)
	assert.Empty(t, second.Coverage.Shortfalls)
	assert.Len(t, published.Findings, 1)
	assert.Empty(t, published.Closed)

	recheck := m.Requests(integration_test.RecheckTask(review.LensCorrectness))
	require.Len(t, recheck, 2)
	assert.Contains(t, recheck[0].Opening[1].Text, `<material kind="earlier_finding">`+"\n"+string(blocker.ID)+" (correctness, blocking)")
	lens := m.Requests(integration_test.LensTask(review.LensCorrectness, "p1"))[0]
	assert.Equal(t, lens.Opening[0], recheck[0].Opening[0])
	assert.Equal(t, lens.Instructions, recheck[0].Instructions)
	assert.Equal(t, lens.Tools, recheck[0].Tools)
	assert.Empty(t, m.Requests(integration_test.RecheckTask(review.LensTests)), "a lens that holds no open finding re-checks nothing")
}

// A lens reminded once that it left a finding unanswered may finish without a
// word on it: the finding stays open, with no answer in its name.
func TestRecheck_AFindingItsLensStaysSilentOnStaysOpen(t *testing.T) {
	fixture, blocker, firstPath := blockedThenFixed(t)
	m := integration_test.NewModel(t, integration_test.Script{Recheck: func(review.Lens, integration_test.Turn) inference.Response {
		return integration_test.Call("finish", `{}`)
	}})

	second, _ := reviewLarge(t, fixture, m, "--previous", firstPath)

	assert.Equal(t, []review.Finding{blocker}, second.Findings)
	assert.Equal(t, review.OutcomeBlocked, second.Verdict.Outcome)
	assert.Empty(t, second.Coverage.Shortfalls)
	assert.Len(t, m.Requests(integration_test.RecheckTask(review.LensCorrectness)), 2)
}

// Nothing is silently lost: a re-check that falls short leaves its finding
// open and the review incomplete, whatever it had answered.
func TestRecheck_ARecheckThatFallsShortLeavesTheReviewIncomplete(t *testing.T) {
	fixture, blocker, firstPath := blockedThenFixed(t)
	m := integration_test.NewModel(t, integration_test.Script{Recheck: func(_ review.Lens, turn integration_test.Turn) inference.Response {
		response := findsFixed(blocker)(turn)
		switch turn.Number {
		case 1:
			return response
		case 2:
			return integration_test.Calls(response.Content[0])
		}
		return inference.Response{Content: []inference.Block{{Kind: inference.BlockText, Text: "Done."}}, Stop: inference.StopFinished}
	}})

	second, published := reviewLarge(t, fixture, m, "--previous", firstPath)

	assert.Equal(t, []review.Finding{blocker}, second.Findings)
	require.Len(t, second.Coverage.Shortfalls, 1)
	assert.Equal(t, review.LensCorrectness, second.Coverage.Shortfalls[0].Lens)
	assert.Equal(t, "earlier findings were not re-checked, so they stay open: it twice ended a turn without calling a tool, and never finished",
		second.Coverage.Shortfalls[0].Reason)
	assert.Equal(t, []review.Outcome{review.OutcomeBlocked, review.OutcomeIncomplete}, second.Verdict.Holds)
	require.Len(t, published.Shortfalls, 1)
	assert.Equal(t, second.Coverage.Shortfalls[0].Reason, published.Shortfalls[0].Reason)
}

// A finding whose lens has since been turned off stays open for a person to
// resolve, even over a fix, and is no shortfall.
func TestRecheck_AFindingWhoseLensIsTurnedOffStaysOpen(t *testing.T) {
	fixture, blocker, firstPath := blockedThenFixed(t)
	settingsPath, _ := operatorSettingsWith(t, "rules: {lenses: {off: [correctness]}}\n")
	m := integration_test.NewModel(t, integration_test.Script{Scout: func(integration_test.Turn) inference.Response {
		return integration_test.Call("submit_plan", `{"intent":"Round the amount.","partitions":[{"hunks":["h1"],"questions":["Is it right?"],"lenses":["security","intent_and_scope","tests"]}]}`)
	}})

	second, _ := reviewLarge(t, fixture, m, "--previous", firstPath, "--settings", settingsPath)

	assert.Equal(t, []review.Finding{blocker}, second.Findings)
	assert.Equal(t, review.OutcomeBlocked, second.Verdict.Outcome)
	assert.Empty(t, second.Coverage.Shortfalls)
	assert.Empty(t, m.Requests(integration_test.RecheckTask(review.LensCorrectness)))
}
