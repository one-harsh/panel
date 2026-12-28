package scenarios

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/review"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// Reviews a branch with a blocking finding, then commits the fix. Returns the
// finding and the path of the first review's artifact.
func blockedThenFixed(t *testing.T, lenses ...review.Lens) (*integration_test.Repository, review.Finding, string) {
	t.Helper()
	fixture := featureBranch(t)
	blocker, path := blockedAt(t, fixture, lenses...)
	fixture.Write("app/orders.py", "def total(price, quantity):\n    amount = round(price * quantity, 2)\n    return amount\n")
	fixture.Commit("Round the amount")
	return fixture, blocker, path
}

// Runs a review in which each given lens raises the same blocking finding.
func blockedAt(t *testing.T, fixture *integration_test.Repository, lenses ...review.Lens) (review.Finding, string) {
	t.Helper()
	raises := map[review.Lens]bool{}
	for _, lens := range lenses {
		raises[lens] = true
	}
	script := integration_test.Script{Lens: func(lens review.Lens, _ review.PartitionID, _ integration_test.Turn) inference.Response {
		if raises[lens] {
			return found("blocking", "app/orders.py", 1, 3)
		}
		return integration_test.Call("finish", `{}`)
	}}
	if len(lenses) > 1 {
		script.Synthesizer = func(turn integration_test.Turn) inference.Response {
			lead, other := minted(turn, "p1-"+string(lenses[0])+"-1"), minted(turn, "p1-"+string(lenses[1])+"-1")
			return integration_test.Call("submit_review", `{"merges":[{"findings":["`+lead+`","`+other+`"],"lead":"`+lead+`"}],"summary":"One unrounded amount."}`)
		}
	}
	first, _ := reviewLarge(t, fixture, integration_test.NewModel(t, script))
	require.Equal(t, review.OutcomeBlocked, first.Verdict.Outcome)
	require.Len(t, first.Findings, 1)
	encoded, err := json.Marshal(first)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "first.json")
	require.NoError(t, os.WriteFile(path, encoded, 0o600))
	return first.Findings[0], path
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

// Also checks that the re-check shares the start of its opening with the other
// lenses, so the provider can reuse it.
func TestRecheck_AFixClosesTheFindingAndTheVerdictFollows(t *testing.T) {
	fixture, blocker, firstPath := blockedThenFixed(t, review.LensCorrectness)
	m := integration_test.NewModel(t, integration_test.Script{Recheck: func(_ review.Lens, turn integration_test.Turn) inference.Response { return findsFixed(blocker)(turn) }})

	second, published := reviewLarge(t, fixture, m, "--previous", firstPath)

	head := second.Change.Standing.Head
	closed := blocker
	closed.Closure = &review.Closure{Cause: review.ClosureFixed, By: "Panel", At: head}
	closed.Rechecks = []review.Recheck{isFixed(review.LensCorrectness, head)}
	assert.Equal(t, []review.Finding{closed}, second.Findings)
	assert.Equal(t, review.OutcomeApprovableClean, second.Verdict.Outcome)
	assert.Empty(t, second.Coverage.Shortfalls)
	assert.Empty(t, m.Requests(integration_test.SynthesizerTask), "nothing open is left to compose")
	assert.Equal(t, surfacev1.OutcomeApprovableClean, published.Verdict.Outcome)
	assert.Empty(t, published.Findings)
	require.Len(t, published.Closed, 1)
	assert.Equal(t, string(blocker.ID), published.Closed[0].ID)
	assert.Equal(t, surfacev1.ClosedFindingCauseFixed, published.Closed[0].Cause)
	assert.Equal(t, surfacev1.Revision(head), *published.Closed[0].At)
	assert.Equal(t, "The code no longer does it.", *published.Closed[0].Reason)

	recheck := m.Requests(integration_test.RecheckTask(review.LensCorrectness))
	require.Len(t, recheck, 2)
	assert.Contains(t, recheck[0].Opening[1].Text, `<material kind="earlier_finding">`+"\n"+string(blocker.ID)+" (correctness, blocking)")
	lens := m.Requests(integration_test.LensTask(review.LensCorrectness, "p1"))[0]
	assert.Equal(t, lens.Opening[0], recheck[0].Opening[0])
	assert.Equal(t, lens.Instructions, recheck[0].Instructions)
	assert.Equal(t, lens.Tools, recheck[0].Tools)
	assert.Empty(t, m.Requests(integration_test.RecheckTask(review.LensTests)), "a lens that holds no open finding re-checks nothing")
}

func TestRecheck_AMergedFindingOneLensStillHoldsStaysOpen(t *testing.T) {
	fixture, blocker, firstPath := blockedThenFixed(t, review.LensCorrectness, review.LensTests)
	require.Len(t, blocker.MergedFrom, 2)
	m := integration_test.NewModel(t, integration_test.Script{Recheck: func(lens review.Lens, turn integration_test.Turn) inference.Response {
		if lens == review.LensTests {
			return integration_test.Rechecked(turn, nil)
		}
		return findsFixed(blocker)(turn)
	}})

	second, published := reviewLarge(t, fixture, m, "--previous", firstPath)

	head := second.Change.Standing.Head
	open := blocker
	open.Rechecks = []review.Recheck{isFixed(review.LensCorrectness, head), {Lens: review.LensTests, Result: review.RecheckHolds, Reason: integration_test.StillThere, At: head}}
	assert.Equal(t, []review.Finding{open}, second.Findings)
	assert.Equal(t, review.OutcomeBlocked, second.Verdict.Outcome)
	require.Len(t, published.Findings, 1)
	assert.Len(t, published.Findings[0].MergedFrom, 2)
	assert.Empty(t, published.Closed)
	assert.Len(t, m.Requests(integration_test.SynthesizerTask), 1, "what is still open is composed")
}

// The second review gives no answer for the finding. If that were recorded as
// "holds", the third review could not close it, because only NOTES.md changes
// between the second and the third.
func TestRecheck_AFixItsLensStaysSilentOnClosesTheFindingAtALaterReview(t *testing.T) {
	fixture, blocker, firstPath := blockedThenFixed(t, review.LensCorrectness)
	silent := integration_test.NewModel(t, integration_test.Script{Recheck: func(review.Lens, integration_test.Turn) inference.Response {
		return integration_test.Call("finish", `{}`)
	}})

	second, _ := reviewLarge(t, fixture, silent, "--previous", firstPath)

	assert.Equal(t, []review.Finding{blocker}, second.Findings)
	assert.Equal(t, review.OutcomeBlocked, second.Verdict.Outcome)
	assert.Empty(t, second.Coverage.Shortfalls)
	assert.Len(t, silent.Requests(integration_test.RecheckTask(review.LensCorrectness)), 2)

	encoded, err := json.Marshal(second)
	require.NoError(t, err)
	secondPath := filepath.Join(t.TempDir(), "second.json")
	require.NoError(t, os.WriteFile(secondPath, encoded, 0o600))
	fixture.Write("NOTES.md", "Amounts are rounded once.\n")
	fixture.Commit("Say how amounts are rounded")
	m := integration_test.NewModel(t, integration_test.Script{Recheck: func(_ review.Lens, turn integration_test.Turn) inference.Response { return findsFixed(blocker)(turn) }})

	third, _ := reviewLarge(t, fixture, m, "--previous", secondPath)

	require.NotNil(t, third.Findings[0].Closure)
	assert.Equal(t, review.ClosureFixed, third.Findings[0].Closure.Cause)
}

// Nothing is silently lost: a re-check that falls short leaves its finding
// open and the review incomplete, whatever it had answered.
func TestRecheck_ARecheckThatFallsShortLeavesTheReviewIncomplete(t *testing.T) {
	fixture, blocker, firstPath := blockedThenFixed(t, review.LensCorrectness)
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

// Example: a finding about a missing test is fixed by adding a test file, not
// by editing the code that the finding cites.
func TestRecheck_AFixInAnotherFileClosesTheFindingWhenItIsCited(t *testing.T) {
	fixture := featureBranch(t)
	untested, firstPath := blockedAt(t, fixture, review.LensTests)
	fixture.Write("tests/test_orders.py", "from app.orders import total\n\n\ndef test_total():\n    assert total(2, 3) == 6\n")
	fixture.Commit("Pin the total")
	pin := review.CodeRef{Path: "tests/test_orders.py", StartLine: 4, EndLine: 5}
	var refusal string
	m := integration_test.NewModel(t, integration_test.Script{Recheck: func(_ review.Lens, turn integration_test.Turn) inference.Response {
		switch turn.Number {
		case 1:
			return integration_test.Call("read_file", `{"path":"app/orders.py"}`)
		case 2:
			return integration_test.Calls(integration_test.Rechecked(turn, map[review.FindingID]review.CodeRef{untested.ID: {Path: "app/orders.py", StartLine: 1, EndLine: 3}}).Content[0])
		case 3:
			refusal = lastToolResult(turn.Request)
			return integration_test.Call("read_file", `{"path":"tests/test_orders.py"}`)
		}
		return integration_test.Rechecked(turn, map[review.FindingID]review.CodeRef{untested.ID: pin})
	}})

	second, _ := reviewLarge(t, fixture, m, "--previous", firstPath)

	assert.Contains(t, refusal, "nothing you cite at the change's head, has changed since")
	require.NotNil(t, second.Findings[0].Closure)
	assert.Equal(t, review.ClosureFixed, second.Findings[0].Closure.Cause)
	assert.Equal(t, []review.CodeRef{pin}, second.Findings[0].Rechecks[0].Citations)
}

// Example: the code with the bug is removed, so no line at the head shows a fix.
func TestRecheck_RemovingTheFileClosesTheFinding(t *testing.T) {
	fixture := featureBranch(t)
	blocker, firstPath := blockedAt(t, fixture, review.LensCorrectness)
	fixture.Git("rm", "--quiet", "app/orders.py")
	fixture.Commit("Drop the order total")
	m := integration_test.NewModel(t, integration_test.Script{Recheck: func(_ review.Lens, turn integration_test.Turn) inference.Response {
		return integration_test.Calls(
			integration_test.Call("recheck_finding", `{"id":"`+string(blocker.ID)+`","result":"fixed","reason":"The total is gone.","gone":"app/orders.py"}`).Content[0],
			integration_test.Call("finish", `{}`).Content[0])
	}})

	second, _ := reviewLarge(t, fixture, m, "--previous", firstPath)

	require.NotNil(t, second.Findings[0].Closure)
	assert.Equal(t, review.ClosureFixed, second.Findings[0].Closure.Cause)
	assert.Equal(t, "app/orders.py", second.Findings[0].Rechecks[0].Gone)
	assert.Equal(t, review.OutcomeApprovableClean, second.Verdict.Outcome)
}

func headGone(artifact []byte, head review.Revision, digit string) []byte {
	return []byte(strings.ReplaceAll(string(artifact), string(head), strings.Repeat(digit, len(head))))
}

// After a force-push, the revision where the finding was raised may no longer
// exist, so there is nothing to diff against.
func TestRecheck_AFixClosesTheFindingAfterItsHeadIsGone(t *testing.T) {
	fixture, blocker, firstPath := blockedThenFixed(t, review.LensCorrectness)
	encoded, err := os.ReadFile(firstPath)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(firstPath, headGone(encoded, blocker.RaisedAt, "d"), 0o600))
	m := integration_test.NewModel(t, integration_test.Script{Recheck: func(_ review.Lens, turn integration_test.Turn) inference.Response { return findsFixed(blocker)(turn) }})

	second, _ := reviewLarge(t, fixture, m, "--previous", firstPath)

	require.NotNil(t, second.Findings[0].Closure)
	assert.Equal(t, review.ClosureFixed, second.Findings[0].Closure.Cause)
	assert.Equal(t, review.OutcomeApprovableClean, second.Verdict.Outcome)
}

// The second review gives no answer for the finding, so only the first
// review's head shows where it was found. A force-push has lost both heads.
func TestRecheck_AfterItsHeadIsGoneAFindingOnUnchangedFilesStaysOpen(t *testing.T) {
	fixture := featureBranch(t)
	blocker, firstPath := blockedAt(t, fixture, review.LensCorrectness)
	fixture.Write("NOTES.md", "Amounts are rounded.\n")
	fixture.Commit("Say how amounts are rounded")
	silent := integration_test.NewModel(t, integration_test.Script{Recheck: func(review.Lens, integration_test.Turn) inference.Response {
		return integration_test.Call("finish", `{}`)
	}})
	second, _ := reviewLarge(t, fixture, silent, "--previous", firstPath)
	encoded, err := json.Marshal(second)
	require.NoError(t, err)
	encoded = headGone(headGone(encoded, blocker.RaisedAt, "d"), second.Change.Standing.Head, "e")
	secondPath := filepath.Join(t.TempDir(), "second.json")
	require.NoError(t, os.WriteFile(secondPath, encoded, 0o600))
	fixture.Write("NOTES.md", "Amounts are rounded once.\n")
	fixture.Commit("Say they are rounded once")
	var refusal string
	m := integration_test.NewModel(t, integration_test.Script{Recheck: func(_ review.Lens, turn integration_test.Turn) inference.Response {
		switch turn.Number {
		case 1:
			return findsFixed(blocker)(turn)
		case 2:
			return integration_test.Calls(findsFixed(blocker)(turn).Content[0])
		}
		refusal = lastToolResult(turn.Request)
		return integration_test.Rechecked(turn, nil)
	}})

	third, _ := reviewLarge(t, fixture, m, "--previous", secondPath)

	assert.Contains(t, refusal, "nothing you cite at the change's head, has changed since "+strings.Repeat("d", len(blocker.RaisedAt)))
	assert.Nil(t, third.Findings[0].Closure)
	assert.Equal(t, review.OutcomeBlocked, third.Verdict.Outcome)
}

// A finding whose lens has since been turned off stays open for a person to
// resolve, even over a fix, and is no shortfall.
func TestRecheck_AFindingWhoseLensIsTurnedOffStaysOpen(t *testing.T) {
	fixture, blocker, firstPath := blockedThenFixed(t, review.LensCorrectness)
	settingsPath, _ := operatorSettingsWith(t, "rules: {lenses: {off: [correctness]}}\n")
	m := integration_test.NewModel(t, integration_test.Script{Scout: func(integration_test.Turn) inference.Response {
		return integration_test.Call("submit_plan", `{"intent":"Round the amount.","risks":[],"partitions":[{"questions":["Is it right?"],"lenses":["security","intent_and_scope","tests"]}]}`)
	}})

	second, _ := reviewLarge(t, fixture, m, "--previous", firstPath, "--settings", settingsPath)

	assert.Equal(t, []review.Finding{blocker}, second.Findings)
	assert.Equal(t, review.OutcomeBlocked, second.Verdict.Outcome)
	assert.Empty(t, second.Coverage.Shortfalls)
	assert.Empty(t, m.Requests(integration_test.RecheckTask(review.LensCorrectness)))
}
