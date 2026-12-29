package conformance

import (
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/persona/charter"
	"github.com/one-harsh/panel/internal/persona/kit"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

// A re-review hands a lens the earlier open finding in its partition, and the
// Synthesizer the same finding beside whatever the lens raised: each works
// with it and finishes, and the earlier finding stands in the review under
// its own id.
func TestConformance_ALensAndTheSynthesizerAreGivenAnEarlierFinding(t *testing.T) {
	provider, model := configuredProvider(t)
	ctx := t.Context()

	fixture := integration_test.NewRepository(t)
	fixture.Write("pricing/pricing.go", pricingBase)
	base := review.Revision(fixture.Commit("base"))
	fixture.Write("pricing/pricing.go", pricingChange)
	head := review.Revision(fixture.Commit("Add an order total with a bulk discount"))

	reader := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())
	hunks, err := reader.Hunks(ctx, base, head)
	require.NoError(t, err)
	patch, err := reader.Diff(ctx, base, head, nil, repository.DiffContext{Lines: tools.ContextLines})
	require.NoError(t, err)

	earlier := review.Finding{
		ID: "0a1b2c3-p1-correctness-1", Lens: review.LensCorrectness, Severity: review.SeverityBlocking,
		Anchor: review.Anchor{Kind: review.AnchorLines, Path: "pricing/pricing.go", StartLine: 13, EndLine: 15},
		Substance: review.Substance{
			Problem: "The discount starts at eleven items, though the description promises it from ten.",
			Impact:  "An order of exactly ten items pays full price.",
			Remedy:  "Compare with quantity >= 10.",
		},
		Citations: []review.CodeRef{{Path: "pricing/pricing.go", StartLine: 13, EndLine: 15}},
	}
	partition := review.Partition{
		ID:         "p1",
		Hunks:      hunks,
		Lenses:     []review.Lens{review.LensCorrectness},
		Assessment: review.Assessment{Connections: "Total is new and calls Discount.", Questions: []string{"Does Total discount the orders the description names?"}},
		Skips: []review.LensSkip{
			{Lens: review.LensSecurity, Reason: "left out of this conformance run"},
			{Lens: review.LensIntentAndScope, Reason: "left out of this conformance run"},
			{Lens: review.LensTests, Reason: "left out of this conformance run"},
		},
	}
	change := review.Change{
		Standing:    review.Standing{Head: head, MergeBase: base, Target: "main"},
		Description: "Add an order total. Orders of ten or more items get 10 percent off.",
	}
	plan := review.Plan{Intent: "Add an order total with a bulk discount.", Scope: review.ScopeWhole, Partitions: []review.Partition{partition}}
	prepared, err := opening.Prepare(opening.Review{Change: change, Plan: plan}, opening.Partition{Plan: partition, Diff: patch, Earlier: []review.Finding{earlier}})
	require.NoError(t, err)

	transcriptPath := filepath.Join(t.TempDir(), "review.jsonl")
	transcript, err := persona.CreateTranscriptFile(transcriptPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = transcript.Close() })
	t.Logf("transcript: %s", transcriptPath)
	runner := persona.NewRunner(provider, transcript, logging.Nop())
	ceiling := operatorSettings(t).Providers[model.Provider].MaxOutputTokens

	specialist := kit.NewSpecialist(reader, change, base, review.LensCorrectness, partition.ID, "9c0d1e2f3a4b", []review.FindingID{earlier.ID}, false, logging.Nop())
	specialist.Reads.Mark(prepared.Shown()...)
	task, err := prepared.Assignment(review.LensCorrectness)
	require.NoError(t, err)
	examined, err := runner.Run(ctx, persona.Assignment{
		Persona: "specialist", Lens: review.LensCorrectness, Partition: partition.ID, Model: model.Name, Effort: model.Effort,
		Charter: charter.Specialists(), Opening: prepared.Opening(), Task: task, OutputCeiling: ceiling,
		Budget: persona.Budget{Tokens: 100_000},
	}, specialist.Box)
	require.NoError(t, err)
	declared := specialist.Declarations.Declared(ctx)
	t.Logf("correctness, turns %d: fresh %d, stored %d, reused %d, output %d", examined.Turns,
		examined.Usage.InputTokens, examined.Usage.CacheWriteTokens, examined.Usage.CachedTokens, examined.Usage.OutputTokens)
	for _, finding := range declared.Findings {
		t.Logf("finding %s (%s) at %s:%d: %s", finding.ID, finding.Severity, finding.Anchor.Path, finding.Anchor.StartLine, finding.Substance.Problem)
	}
	require.True(t, examined.Finished, "the lens fell short: %s", examined.Shortfall)

	synthesized, err := opening.PrepareSynthesis(opening.Synthesis{Change: change, Plan: plan, Earlier: []review.Finding{earlier}, Findings: declared.Findings})
	require.NoError(t, err)
	synthesizer := kit.NewSynthesizer([]review.Finding{earlier}, declared.Findings, nil, logging.Nop())
	composed, err := runner.Run(ctx, persona.Assignment{
		Persona: "synthesizer", Model: model.Name, Effort: model.Effort, Charter: charter.Synthesizer(),
		Opening: synthesized.Opening(), Task: synthesized.Assignment(), OutputCeiling: ceiling,
		Budget: persona.Budget{Tokens: 44_000},
	}, synthesizer.Box)
	require.NoError(t, err)
	require.NoError(t, transcript.Close())

	reviewed := synthesizer.Synthesis.Reviewed()
	t.Logf("synthesizer, turns %d: fresh %d, stored %d, reused %d, output %d", composed.Turns,
		composed.Usage.InputTokens, composed.Usage.CacheWriteTokens, composed.Usage.CachedTokens, composed.Usage.OutputTokens)
	t.Logf("summary: %s", reviewed.Summary)
	for _, finding := range reviewed.Findings {
		t.Logf("%s (%s): %d merged", finding.ID, finding.Severity, len(finding.MergedFrom))
	}
	require.True(t, composed.Finished, "the Synthesizer fell short: %s", composed.Shortfall)
	assert.NotEmpty(t, reviewed.Summary)
	assert.True(t, slices.ContainsFunc(reviewed.Findings, func(f review.Finding) bool { return f.ID == earlier.ID }),
		"the earlier finding stands under its own id, alone or leading a merge")
	// The model's wording varies, so match several phrasings. A missing test is
	// another issue, even one that names the comparison.
	missingTest := regexp.MustCompile(`(?i)\b(un)?test(s|ed|ing)?\b`)
	comparison := regexp.MustCompile(`(?i)>=|>\s*10\b|\boff[- ]by[- ]one\b|\bexactly (ten|10)\b|\b(eleven|11)\b`)
	for _, finding := range reviewed.Findings {
		problem := finding.Substance.Problem
		assert.False(t, finding.ID != earlier.ID && comparison.MatchString(problem) && !missingTest.MatchString(problem),
			"%s stands beside the earlier finding on the same comparison, unmerged: %s", finding.ID, problem)
	}
}
