package conformance

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/persona/charter"
	"github.com/one-harsh/panel/internal/persona/kit"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools/declare"
)

// A Synthesizer merges two lenses' reports of one missing check, and leaves
// apart a different problem in the same file and a finding in another file.
func TestConformance_TheSynthesizerMergesOnlyTheSameIssue(t *testing.T) {
	orders := review.Hunk{Path: "app/orders.py", OldStart: 4, OldLines: 1, NewStart: 4, NewLines: 4}
	tests := review.Hunk{Path: "tests/test_orders.py", OldStart: 6, NewStart: 7, NewLines: 3}
	findings := []review.Finding{
		{
			ID: "p1-correctness-1", Lens: review.LensCorrectness, Severity: review.SeverityAdvisory,
			Anchor: review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 4, EndLine: 7},
			Substance: review.Substance{
				Problem: "total() accepts a quantity below one and prices it.",
				Impact:  "An order of -10 items has a negative total.",
				Remedy:  "Reject a quantity below one before pricing.",
			},
			Citations: []review.CodeRef{{Path: "app/orders.py", StartLine: 4, EndLine: 7}},
		},
		{
			ID: "p1-correctness-2", Lens: review.LensCorrectness, Severity: review.SeverityAdvisory,
			Anchor: review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 6, EndLine: 6},
			Substance: review.Substance{
				Problem: "The discount uses integer division, so 10 percent of 15 is taken as 1.",
				Impact:  "Small orders over the threshold are overcharged by a fraction of a unit.",
				Remedy:  "Compute the discount in exact arithmetic and round once.",
			},
			Citations: []review.CodeRef{{Path: "app/discount.py", StartLine: 1, EndLine: 2}},
		},
		{
			ID: "p1-security-1", Lens: review.LensSecurity, Severity: review.SeverityBlocking,
			Anchor: review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 5, EndLine: 6},
			Substance: review.Substance{
				Problem: "A buyer can submit a negative quantity, which total() prices without checking.",
				Impact:  "The order's total is negative, so the buyer is credited instead of charged.",
				Remedy:  "Refuse quantities below one where the order is priced.",
			},
			Citations: []review.CodeRef{{Path: "app/orders.py", StartLine: 4, EndLine: 7}},
		},
		{
			ID: "p1-tests-1", Lens: review.LensTests, Severity: review.SeverityAdvisory,
			Anchor: review.Anchor{Kind: review.AnchorFile, Path: "tests/test_orders.py"},
			Substance: review.Substance{
				Problem: "No test orders exactly ten items, the threshold itself.",
				Impact:  "Moving the threshold by one would go unnoticed.",
				Remedy:  "Add a test for an order of ten.",
			},
			Citations: []review.CodeRef{{Path: "tests/test_orders.py", StartLine: 7, EndLine: 9}},
		},
	}

	reviewed := composedBy(t, opening.Synthesis{
		Change: review.Change{Description: "Orders of ten or more items get 10 percent off."},
		Plan: review.Plan{
			Intent: "Give orders of ten or more items a 10 percent discount, with a test.",
			Scope:  review.ScopeWhole,
			Partitions: []review.Partition{{
				ID:     "p1",
				Hunks:  []review.Hunk{orders, tests},
				Lenses: []review.Lens{review.LensCorrectness, review.LensSecurity, review.LensIntentAndScope, review.LensTests},
			}},
		},
		Findings: findings,
	})

	require.Len(t, reviewed, 3, "the negative quantity is one issue; the rest stay apart")
	appears := map[review.FindingID]int{}
	for _, finding := range reviewed {
		if len(finding.MergedFrom) == 0 {
			appears[finding.ID]++
			continue
		}
		assert.Equal(t, review.SeverityBlocking, finding.Severity)
		for _, origin := range finding.MergedFrom {
			appears[origin.ID]++
		}
	}
	assert.Equal(t, map[review.FindingID]int{"p1-correctness-1": 1, "p1-correctness-2": 1, "p1-security-1": 1, "p1-tests-1": 1}, appears)
}

// One issue seen from two files is merged, and what needs a fix of its own is
// not: the same mistake in two files, and a defect beside its missing test.
func TestConformance_TheSynthesizerMergesAcrossFilesOnlyWhatOneFixRemoves(t *testing.T) {
	raised := func(id review.FindingID, lens review.Lens, severity review.Severity, path string, start, end int, substance review.Substance) review.Finding {
		return review.Finding{
			ID: id, Lens: lens, Severity: severity,
			Anchor:    review.Anchor{Kind: review.AnchorLines, Path: path, StartLine: start, EndLine: end},
			Substance: substance,
			Citations: []review.CodeRef{{Path: path, StartLine: start, EndLine: end}},
		}
	}
	findings := []review.Finding{
		raised("p1-intent_and_scope-1", review.LensIntentAndScope, review.SeverityBlocking, "app/orders.py", 4, 9, review.Substance{
			Problem: "total() now returns cents, but the invoice still prints its result as whole units.",
			Impact:  "Every invoice shows a hundred times what the buyer owes.",
			Remedy:  "Convert the total to units where the invoice prints it.",
		}),
		raised("p1-correctness-1", review.LensCorrectness, review.SeverityAdvisory, "app/refunds.py", 3, 8, review.Substance{
			Problem: "refund() accepts an amount larger than what was paid.",
			Impact:  "A buyer can be refunded more than they spent.",
			Remedy:  "Reject an amount above what was paid.",
		}),
		raised("p1-correctness-2", review.LensCorrectness, review.SeverityAdvisory, "app/order_export.py", 5, 12, review.Substance{
			Problem: "The export file is left open when writing a row fails.",
			Impact:  "Each failed export of orders leaks a file handle.",
			Remedy:  "Close the file whether or not writing succeeds.",
		}),
		raised("p2-correctness-1", review.LensCorrectness, review.SeverityBlocking, "app/invoice.py", 11, 11, review.Substance{
			Problem: "print_invoice() prints the total as whole units, though total() now returns cents.",
			Impact:  "The amount shown is a hundred times too large.",
			Remedy:  "Divide the total by 100 before printing it.",
		}),
		raised("p2-correctness-2", review.LensCorrectness, review.SeverityAdvisory, "app/refund_export.py", 5, 12, review.Substance{
			Problem: "The export file is left open when writing a row fails.",
			Impact:  "Each failed export of refunds leaks a file handle.",
			Remedy:  "Close the file whether or not writing succeeds.",
		}),
		raised("p2-tests-1", review.LensTests, review.SeverityAdvisory, "tests/test_refunds.py", 1, 9, review.Substance{
			Problem: "No test refunds more than what was paid.",
			Impact:  "Whether such a refund is refused can change unnoticed.",
			Remedy:  "Add a test that refunds more than was paid.",
		}),
	}
	added := func(path string, lines int) review.Hunk { return review.Hunk{Path: path, NewStart: 1, NewLines: lines} }
	lenses := []review.Lens{review.LensCorrectness, review.LensSecurity, review.LensIntentAndScope, review.LensTests}

	reviewed := composedBy(t, opening.Synthesis{
		Change: review.Change{Description: "Price orders in cents, add refunds, and export both."},
		Plan: review.Plan{
			Intent: "Price orders in cents, add refunds, and export orders and refunds to files.",
			Scope:  review.ScopeWhole,
			Partitions: []review.Partition{
				{ID: "p1", Hunks: []review.Hunk{added("app/orders.py", 9), added("app/refunds.py", 8), added("app/order_export.py", 12)}, Lenses: lenses},
				{ID: "p2", Hunks: []review.Hunk{added("app/invoice.py", 14), added("app/refund_export.py", 12), added("tests/test_refunds.py", 9)}, Lenses: lenses},
			},
		},
		Findings: findings,
	})

	var merges [][]review.FindingID
	for _, finding := range reviewed {
		var members []review.FindingID
		for _, origin := range finding.MergedFrom {
			members = append(members, origin.ID)
		}
		if len(members) > 0 {
			merges = append(merges, members)
		}
	}
	assert.Equal(t, [][]review.FindingID{{"p1-intent_and_scope-1", "p2-correctness-1"}}, merges)
}

// A new finding joins a closed one, so the summary written again leaves it out
// and still covers the other.
func TestConformance_TheSummaryWrittenAgainLeavesOutWhatStaysClosed(t *testing.T) {
	raised := func(id review.FindingID, lines int, substance review.Substance) review.Finding {
		return review.Finding{
			ID: id, Lens: review.LensCorrectness, Severity: review.SeverityBlocking, Substance: substance,
			Anchor:    review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: lines, EndLine: lines + 1},
			Citations: []review.CodeRef{{Path: "app/orders.py", StartLine: lines, EndLine: lines + 1}},
		}
	}
	divides := review.Substance{
		Problem: "average divides by the number of totals without checking that there are any.",
		Impact:  "An empty list makes it raise ZeroDivisionError.",
		Remedy:  "Return 0 when totals is empty.",
	}
	closed := raised("0a1b2c3-p1-correctness-1", 1, divides)
	closed.Closure = &review.Closure{Cause: review.ClosureWithdrawn, By: "Panel", At: "0a1b2c3"}
	again := raised("p1-correctness-1", 1, divides)
	stands := raised("p1-correctness-2", 5, review.Substance{
		Problem: "price_after_discount returns the discount instead of the price left after it.",
		Impact:  "An order of 100 with 10 percent off is charged 10.",
		Remedy:  "Subtract the discount from the price.",
	})
	given := opening.Synthesis{
		Change: review.Change{Description: "Adds an average of order totals and the price after a discount."},
		Plan: review.Plan{
			Intent: "Add an average and a discounted price.",
			Scope:  review.ScopeWhole,
			Partitions: []review.Partition{{
				ID:     "p1",
				Hunks:  []review.Hunk{{Path: "app/orders.py", NewStart: 1, NewLines: 6}},
				Lenses: []review.Lens{review.LensCorrectness, review.LensSecurity, review.LensIntentAndScope, review.LensTests},
			}},
		},
		Findings: []review.Finding{again, stands},
		Closed:   []review.Finding{closed},
	}
	synthesized, err := opening.PrepareSynthesis(given)
	require.NoError(t, err)

	first := synthesizedBy(t, given, synthesized.Assignment())
	assert.Equal(t, closed.ID, first.Findings[0].RecursOf)
	second := synthesizedBy(t, given, synthesized.SummaryAgain([]review.FindingID{again.ID}))

	assert.NotRegexp(t, `(?i)average|\bempty\b|zero ?division|by[- ]zero|\bclosed\b`, second.Summary)
	assert.Regexp(t, `(?i)discount`, second.Summary)
}

func composedBy(t *testing.T, given opening.Synthesis) []review.Finding {
	t.Helper()
	synthesized, err := opening.PrepareSynthesis(given)
	require.NoError(t, err)
	return synthesizedBy(t, given, synthesized.Assignment()).Findings
}

func synthesizedBy(t *testing.T, given opening.Synthesis, task string) declare.Reviewed {
	t.Helper()
	provider, model := configuredProvider(t)
	synthesized, err := opening.PrepareSynthesis(given)
	require.NoError(t, err)

	transcriptPath := filepath.Join(t.TempDir(), "review.jsonl")
	transcript, err := persona.CreateTranscriptFile(transcriptPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = transcript.Close() })
	t.Logf("transcript: %s", transcriptPath)

	synthesizer := kit.NewSynthesizer(nil, given.Findings, given.Closed, logging.Nop())
	result, err := persona.NewRunner(provider, transcript, logging.Nop()).Run(t.Context(), persona.Assignment{
		Persona:       "synthesizer",
		Model:         model.Name,
		Effort:        model.Effort,
		Charter:       charter.Synthesizer(),
		Opening:       synthesized.Opening(),
		Task:          task,
		OutputCeiling: operatorSettings(t).Providers[model.Provider].MaxOutputTokens,
		// What the Convener grants for this many findings.
		Budget: persona.Budget{Tokens: 40_000 + 2_000*len(given.Findings)},
	}, synthesizer.Box)
	require.NoError(t, err)
	require.NoError(t, transcript.Close())

	reviewed := synthesizer.Synthesis.Reviewed()
	t.Logf("turns %d: fresh %d, stored %d, reused %d, output %d",
		result.Turns, result.Usage.InputTokens, result.Usage.CacheWriteTokens, result.Usage.CachedTokens, result.Usage.OutputTokens)
	t.Logf("summary: %s", reviewed.Summary)
	for _, finding := range reviewed.Findings {
		t.Logf("%s (%s): %d merged", finding.ID, finding.Severity, len(finding.MergedFrom))
	}

	require.True(t, result.Finished, "the Synthesizer fell short: %s", result.Shortfall)
	assert.NotEmpty(t, reviewed.Summary)
	return reviewed
}
