package opening

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/review"
)

func synthesis() Synthesis {
	return Synthesis{
		Change: review.Change{
			Description: "Give bulk orders a discount.",
			Issues:      []review.Issue{{Reference: "#7", Title: "Bulk pricing", Body: "Customers ask for it."}},
		},
		Plan: review.Plan{
			Intent: "Discount orders of ten or more.",
			Scope:  review.ScopeWhole,
			Partitions: []review.Partition{{
				ID:          "p1",
				Hunks:       []review.Hunk{{Path: "app/orders.py", OldStart: 4, OldLines: 1, NewStart: 4, NewLines: 4}},
				Orientation: []review.CodeRef{{Path: "app/discount.py", StartLine: 1, EndLine: 2}},
				Assessment:  review.Assessment{Connections: "Calls the discount helper.", Questions: []string{"Does the threshold include ten?"}},
				Lenses:      []review.Lens{review.LensCorrectness, review.LensSecurity, review.LensIntentAndScope},
				Skips:       []review.LensSkip{{Lens: review.LensTests, Reason: "no test changed"}},
			}},
			Excluded: []review.Exclusion{{Hunk: review.Hunk{Path: "gen/orders_pb2.py"}, Reason: "generated: protoc"}},
		},
		Findings: []review.Finding{
			{
				ID: "p1-correctness-1", Lens: review.LensCorrectness, Severity: review.SeverityAdvisory,
				Anchor:    review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 5, EndLine: 7},
				Substance: review.Substance{Problem: "A negative quantity is priced.", Impact: "Totals go negative.", Remedy: "Reject it.", Proposal: "if quantity < 1: raise ValueError"},
				Citations: []review.CodeRef{{Path: "app/orders.py", StartLine: 5, EndLine: 7}},
			},
			{
				ID: "p1-intent_and_scope-1", Lens: review.LensIntentAndScope, Severity: review.SeverityBlocking,
				Anchor:    review.Anchor{Kind: review.AnchorChange},
				Substance: review.Substance{Problem: "The service is not described.", Impact: "Reviewers miss it.", Remedy: "Describe it."},
				Quotes:    []review.Quote{{Source: review.QuoteIssue, Reference: "#7", Text: "Customers ask for it."}},
			},
		},
	}
}

func TestPrepareSynthesis_GivesTheDescriptionThePlanAndEveryFinding(t *testing.T) {
	prepared, err := PrepareSynthesis(synthesis())
	require.NoError(t, err)

	opening := prepared.Opening()
	require.Len(t, opening, 1)
	assert.False(t, opening[0].Shared)
	text := opening[0].Text
	at := -1
	for _, part := range []string{
		`<material kind="description">` + "\nGive bulk orders a discount.",
		`<material kind="plan">` + "\nIntent: Discount orders of ten or more.",
		"tests is not examined here: no test changed",
		"gen/orders_pb2.py @@ -0,0 +0,0 @@: generated: protoc",
		`<material kind="finding">` + "\np1-correctness-1 (correctness, advisory)\nAt: app/orders.py, lines 5–7\n" +
			"Problem: A negative quantity is priced.\nImpact: Totals go negative.\nRemedy: Reject it.\n" +
			"Proposal: if quantity < 1: raise ValueError\nCites: app/orders.py, lines 5–7, at the change's head",
		`<material kind="finding">` + "\np1-intent_and_scope-1 (intent_and_scope, blocking)\nAt: the change as a whole",
		`Quotes the issue #7: "Customers ask for it."`,
	} {
		next := strings.Index(text, part)
		assert.Greater(t, next, at, part)
		at = next
	}
	assert.Equal(t, `<assignment role="synthesizer"/>`, prepared.Assignment())
}

func TestPrepareSynthesis_LeavesOutTheScoutsReasoningAndTheIssues(t *testing.T) {
	prepared, err := PrepareSynthesis(synthesis())
	require.NoError(t, err)

	text := prepared.Opening()[0].Text
	for _, absent := range []string{"Calls the discount helper.", "Does the threshold include ten?", "app/discount.py", "Bulk pricing"} {
		assert.NotContains(t, text, absent)
	}
}

func TestPrepareSynthesis_ANotDescribedChangeAndAFileAnchor(t *testing.T) {
	s := synthesis()
	s.Change.Description = " "
	s.Findings = s.Findings[:1]
	s.Findings[0].Anchor = review.Anchor{Kind: review.AnchorFile, Path: "app/orders.py"}

	prepared, err := PrepareSynthesis(s)
	require.NoError(t, err)

	text := prepared.Opening()[0].Text
	assert.True(t, strings.HasPrefix(text, "The change has no description."))
	assert.Contains(t, text, "\nAt: app/orders.py\n")
}

// With no findings there is nothing to merge or summarize, so the
// Synthesizer is not run at all.
func TestPrepareSynthesis_RefusesWhenThereIsNothingToSynthesize(t *testing.T) {
	s := synthesis()
	s.Findings = nil

	_, err := PrepareSynthesis(s)

	assert.ErrorIs(t, err, errNothingToSynthesize)
}

// Earlier findings still open stand in the review, so they alone are enough
// to summarize.
func TestPrepareSynthesis_EarlierFindingsAloneAreSynthesized(t *testing.T) {
	s := synthesis()
	s.Earlier, s.Findings = s.Findings, nil

	_, err := PrepareSynthesis(s)

	assert.NoError(t, err)
}

// The Synthesizer is given the earlier open findings, each marked as earlier,
// ahead of this review's own.
func TestPrepareSynthesis_GivesTheEarlierOpenFindingsAheadOfTheNewOnes(t *testing.T) {
	s := synthesis()
	s.Earlier = []review.Finding{{
		ID: "0a1b2c3-p1-correctness-4", Lens: review.LensCorrectness, Severity: review.SeverityBlocking,
		Anchor:    review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 5, EndLine: 6},
		Substance: review.Substance{Problem: "A negative quantity is priced.", Impact: "Totals go negative.", Remedy: "Reject it."},
	}}

	prepared, err := PrepareSynthesis(s)
	require.NoError(t, err)

	text := prepared.Opening()[0].Text
	earlier := strings.Index(text, `<material kind="earlier_finding">`+"\n0a1b2c3-p1-correctness-4 (correctness, blocking)\nAt: app/orders.py, lines 5–6\n")
	first := strings.Index(text, `<material kind="finding">`+"\np1-correctness-1")
	assert.Greater(t, earlier, strings.Index(text, `<material kind="plan">`))
	assert.Greater(t, first, earlier)
}

func TestPrepareSynthesis_GivesTheClosedFindingsShortlyAndOnlyBesideANewOne(t *testing.T) {
	s := synthesis()
	closed := s.Findings[0]
	closed.ID, closed.Closure = "0a1b2c3-p1-correctness-4", &review.Closure{Cause: review.ClosureResolvedByPerson, At: "0a1b2c3"}
	s.Closed = []review.Finding{closed}

	prepared, err := PrepareSynthesis(s)
	require.NoError(t, err)
	assert.Contains(t, prepared.Opening()[0].Text, `<material kind="closed_finding">`+"\n0a1b2c3-p1-correctness-4 (correctness, advisory)\n"+
		"At: app/orders.py, lines 5–7\nClosed as: resolved by a person\nProblem: A negative quantity is priced.\n</material>")

	s.Earlier, s.Findings = s.Findings, nil
	prepared, err = PrepareSynthesis(s)
	require.NoError(t, err)
	assert.NotContains(t, prepared.Opening()[0].Text, "closed_finding")
}

func TestSummaryAgain_NamesEveryFindingTheSummaryLeavesOut(t *testing.T) {
	prepared, err := PrepareSynthesis(synthesis())
	require.NoError(t, err)

	assert.Contains(t, prepared.SummaryAgain([]review.FindingID{"p1-correctness-1", "p1-tests-2"}), "no longer part of it: p1-correctness-1, p1-tests-2.")
}
