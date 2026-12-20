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
)

// A Synthesizer merges two lenses' reports of one missing check, and leaves
// apart a different problem in the same file and a finding in another file.
func TestConformance_TheSynthesizerMergesOnlyTheSameIssue(t *testing.T) {
	provider, model := configuredProvider(t)
	ctx := t.Context()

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

	synthesized, err := opening.PrepareSynthesis(opening.Synthesis{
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
	require.NoError(t, err)

	transcriptPath := filepath.Join(t.TempDir(), "review.jsonl")
	transcript, err := persona.CreateTranscriptFile(transcriptPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = transcript.Close() })
	t.Logf("transcript: %s", transcriptPath)

	// The budget the Convener grants for four findings, under the operator's ceiling.
	synthesizer := kit.NewSynthesizer(nil, findings, logging.Nop())
	result, err := persona.NewRunner(provider, transcript, logging.Nop()).Run(ctx, persona.Assignment{
		Persona:       "synthesizer",
		Model:         model.Name,
		Effort:        model.Effort,
		Charter:       charter.Synthesizer(),
		Opening:       synthesized.Opening(),
		Task:          synthesized.Assignment(),
		OutputCeiling: operatorSettings(t).Providers[model.Provider].MaxOutputTokens,
		Budget:        persona.Budget{Tokens: 48_000},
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
	require.Len(t, reviewed.Findings, 3, "the negative quantity is one issue; the rest stay apart")
	appears := map[review.FindingID]int{}
	for _, finding := range reviewed.Findings {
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
