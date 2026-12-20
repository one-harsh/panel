package conformance

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/convener"
	"github.com/one-harsh/panel/internal/gate"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules"
	"github.com/one-harsh/panel/internal/rules/settings"
)

// A whole review of a real small change: planned, examined, composed and
// decided, with every persona against a real model.
func TestConformance_TheConvenerReviewsASmallChange(t *testing.T) {
	provider, model := configuredProvider(t)
	dir, base, head := ordersChange(t)
	reader := repository.NewGit(dir, repository.Exec{}, logging.Nop())

	transcriptPath := filepath.Join(t.TempDir(), "review.jsonl")
	transcript, err := persona.CreateTranscriptFile(transcriptPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = transcript.Close() })
	t.Logf("transcript: %s", transcriptPath)

	c := convener.New(convener.Config{
		Runner: persona.NewRunner(provider, transcript, logging.Nop()),
		Gate:   gate.Gate{},
		Reader: reader,
		Model:  model,
		// The operator's time limit, when it sets one, so the lane sends what a
		// timed review sends.
		Budget:        settings.Budget{TokenCap: 1_000_000, TimeLimit: operatorSettings(t).Budget.TimeLimit},
		CacheLifetime: operatorSettings(t).Providers[model.Provider].CacheLifetime,
		OutputCeiling: operatorSettings(t).Providers[model.Provider].MaxOutputTokens,
		Operator:      rules.Operator{},
		Logger:        logging.Nop(),
	})
	artifact, err := c.Review(t.Context(), convener.Request{
		Change: review.Change{
			Repository:  "conformance/orders",
			Standing:    review.Standing{Head: head, MergeBase: base, Target: "main"},
			Description: "Orders of ten or more items get 10 percent off. Also adds an Orders service to the schema, with its generated client.",
		},
		BaseRevision: base,
	})
	require.NoError(t, err)
	require.NoError(t, transcript.Close())

	t.Logf("verdict: %s %v", artifact.Verdict.Outcome, artifact.Verdict.Holds)
	t.Logf("summary: %s", artifact.Summary)
	for _, partition := range artifact.Plan.Partitions {
		t.Logf("%s, examined by %v", partition.ID, partition.Lenses)
	}
	for _, finding := range artifact.Findings {
		t.Logf("%s (%s, %d merged): %s", finding.ID, finding.Severity, len(finding.MergedFrom), finding.Substance.Problem)
	}
	for _, risk := range artifact.Risks {
		t.Logf("risk (%s): %s", risk.Source, risk.Reason)
	}
	for _, shortfall := range artifact.Coverage.Shortfalls {
		t.Logf("shortfall %s/%s: %s %s", shortfall.Partition, shortfall.Lens, shortfall.Reason, shortfall.Claim)
	}
	for _, used := range artifact.Usage {
		t.Logf("%s %s %s: fresh %d, stored %d, reused %d, output %d", used.Persona, used.Partition, used.Lens,
			used.InputTokens, used.CacheWriteTokens, used.CachedTokens, used.OutputTokens)
	}

	assert.NotEmpty(t, artifact.Plan.Partitions)
	assert.Equal(t, "scout", artifact.Usage[0].Persona)
	assert.True(t, slices.ContainsFunc(artifact.Plan.Excluded, func(e review.Exclusion) bool { return e.Hunk.Path == "gen/orders_pb2.py" }),
		"a file generated before the change stays out")
	assert.NotEmpty(t, artifact.Verdict.Outcome)
}
