package conformance

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/convener"
	"github.com/one-harsh/panel/internal/gate"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules"
	"github.com/one-harsh/panel/internal/rules/settings"
)

const (
	totalsBase  = "def total(price, quantity):\n    return price * quantity\n"
	totalsFirst = `def total(price, quantity):
    amount = price * quantity
    if quantity > 10:
        return amount - amount // 10
    return amount


def average(totals):
    return sum(totals) // len(totals)
`
)

// The first two findings are in the file that the fix edits, so the changed file
// alone does not tell them apart. The third is in a file that was removed.
func TestConformance_AReReviewClosesOnlyTheFindingsThatWereFixed(t *testing.T) {
	provider, model := configuredProvider(t)
	fixture := integration_test.NewRepository(t)
	// A fresh first line makes what this run's personas share new to the
	// provider, so what a re-check reuses of it, this review stored.
	notes := fmt.Sprintf("Conformance run %d.\nAmounts are whole cents.\n", time.Now().UnixNano())
	for i := range 60 {
		notes += fmt.Sprintf("Region %d prices orders in app/orders.py, and keeps no pricing of its own.\n", i+1)
	}
	fixture.Write("AGENTS.md", notes)
	fixture.Write("app/orders.py", totalsBase)
	base := review.Revision(fixture.Commit("base"))
	fixture.Write("app/orders.py", totalsFirst)
	fixture.Write("app/legacy.py", "def parse(line):\n    return eval(line)\n")
	first := review.Revision(fixture.Commit("Add a bulk discount and an average"))
	fixture.Write("app/orders.py", strings.Replace(totalsFirst, "quantity > 10", "quantity >= 10", 1))
	fixture.Git("rm", "--quiet", "app/legacy.py")
	head := review.Revision(fixture.Commit("Discount from ten items"))

	finding := func(id string, start, end int, problem, impact, remedy string) review.Finding {
		return review.Finding{
			ID: review.FindingID(string(first[:7]) + "-p1-correctness-" + id), Lens: review.LensCorrectness, Severity: review.SeverityBlocking, RaisedAt: first,
			Anchor:    review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: start, EndLine: end},
			Substance: review.Substance{Problem: problem, Impact: impact, Remedy: remedy},
			Citations: []review.CodeRef{{Path: "app/orders.py", StartLine: start, EndLine: end}},
		}
	}
	fixed := finding("1", 3, 4, "The discount starts at eleven items, though the description promises it from ten.",
		"An order of exactly ten items pays full price.", "Compare with quantity >= 10.")
	holds := finding("2", 8, 9, "average divides by the number of totals without checking that there are any.",
		"A customer with no orders makes it raise ZeroDivisionError.", "Return 0 when totals is empty.")
	removed := finding("3", 1, 2, "parse evaluates a line of an order file as code.",
		"Anyone who can write an order file runs code in the service.", "Parse the line as data.")
	removed.Anchor.Path, removed.Citations[0].Path = "app/legacy.py", "app/legacy.py"
	change := review.Change{
		Repository:  "conformance/orders",
		Standing:    review.Standing{Head: first, MergeBase: base, Target: "main"},
		Description: "Orders of ten or more items get 10 percent off. Adds average, which gives a customer's average total, 0 for one with no orders.",
	}
	previous := review.Artifact{Version: review.ArtifactVersion, Change: change, Findings: []review.Finding{fixed, holds, removed},
		Verdict: review.Verdict{Outcome: review.OutcomeBlocked, Holds: []review.Outcome{review.OutcomeBlocked}}}
	change.Standing.Head = head

	transcriptPath := filepath.Join(t.TempDir(), "review.jsonl")
	transcript, err := persona.CreateTranscriptFile(transcriptPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = transcript.Close() })
	t.Logf("transcript: %s", transcriptPath)
	c := convener.New(convener.Config{
		Runner:        persona.NewRunner(provider, transcript, logging.Nop()),
		Gate:          gate.Gate{},
		Reader:        repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop()),
		Model:         model,
		Budget:        settings.Budget{TokenCap: 1_000_000, TimeLimit: operatorSettings(t).Budget.TimeLimit},
		CacheLifetime: operatorSettings(t).Providers[model.Provider].CacheLifetime,
		OutputCeiling: operatorSettings(t).Providers[model.Provider].MaxOutputTokens,
		Operator:      rules.Operator{},
		Logger:        logging.Nop(),
	})

	artifact, err := c.Review(t.Context(), convener.Request{Change: change, BaseRevision: base, Previous: &previous})
	require.NoError(t, err)
	require.NoError(t, transcript.Close())

	t.Logf("verdict: %s %v", artifact.Verdict.Outcome, artifact.Verdict.Holds)
	for _, found := range artifact.Findings {
		t.Logf("%s (%s, %d merged, closed %t): %s", found.ID, found.Severity, len(found.MergedFrom), found.Closure != nil, found.Substance.Problem)
		for _, recheck := range found.Rechecks {
			t.Logf("  %s says it is %s: %s %v %s", recheck.Lens, recheck.Result, recheck.Reason, recheck.Citations, recheck.Gone)
		}
	}
	for _, shortfall := range artifact.Coverage.Shortfalls {
		t.Logf("shortfall %s/%s: %s %s", shortfall.Partition, shortfall.Lens, shortfall.Reason, shortfall.Claim)
	}
	for _, used := range artifact.Usage {
		t.Logf("%s %s %s: fresh %d, stored %d, reused %d, output %d", used.Persona, used.Partition, used.Lens,
			used.InputTokens, used.CacheWriteTokens, used.CachedTokens, used.OutputTokens)
	}
	firstTurns(t, transcriptPath)

	require.GreaterOrEqual(t, len(artifact.Findings), 3)
	require.Len(t, artifact.Findings[0].Rechecks, 1, "the re-check finished")
	require.NotNil(t, artifact.Findings[0].Closure, "the discount now starts at ten items")
	assert.Equal(t, review.ClosureFixed, artifact.Findings[0].Closure.Cause)
	assert.Equal(t, head, artifact.Findings[0].Closure.At)
	require.Len(t, artifact.Findings[1].Rechecks, 1, "the re-check answered for both")
	assert.Equal(t, review.RecheckHolds, artifact.Findings[1].Rechecks[0].Result, "average still divides by zero")
	assert.Nil(t, artifact.Findings[1].Closure)
	require.Len(t, artifact.Findings[2].Rechecks, 1, "the re-check answered for the removed file too")
	assert.Equal(t, "app/legacy.py", artifact.Findings[2].Rechecks[0].Gone)
	assert.NotNil(t, artifact.Findings[2].Closure, "its file was removed")
	assert.Equal(t, review.OutcomeBlocked, artifact.Verdict.Outcome)
}
