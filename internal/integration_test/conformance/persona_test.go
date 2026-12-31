package conformance

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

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

const pricingBase = `package pricing

// Discount returns price with percent taken off, where percent is between 0
// and 100.
func Discount(price, percent int) int {
	return price - price*percent/100
}
`

// The planted issue: the description promises the discount from ten items,
// and the code gives it only from eleven.
const pricingChange = pricingBase + `
// Total returns what quantity items cost at price each, with 10 percent off
// an order of ten or more.
func Total(price, quantity int) int {
	total := price * quantity
	if quantity > 10 {
		return Discount(total, 10)
	}
	return total
}
`

// Shared inputs, separate reasoning, measured: two lenses examine one
// partition from one opening, each reads and declares through its tools, and
// the second reuses the opening the first stored.
func TestConformanceReuse_TwoLensesExamineAPartitionFromOneOpening(t *testing.T) {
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
	listing, err := reader.List(ctx, base, "")
	require.NoError(t, err)
	before, err := tools.ReadLines(ctx, reader, base, review.SideMergeBase, "pricing/pricing.go")
	require.NoError(t, err)

	orientation := review.CodeRef{Path: "pricing/pricing.go", StartLine: 1, EndLine: len(before), At: review.SideMergeBase}
	partition := review.Partition{
		ID:          "p1",
		Hunks:       hunks,
		Lenses:      []review.Lens{review.LensCorrectness, review.LensSecurity},
		Orientation: []review.CodeRef{orientation},
		Assessment: review.Assessment{
			Connections: "Total is new and calls Discount, which the change leaves as it was.",
			Questions:   []string{"How does Total use Discount?"},
		},
		Skips: []review.LensSkip{
			{Lens: review.LensIntentAndScope, Reason: "left out of this conformance run"},
			{Lens: review.LensTests, Reason: "left out of this conformance run"},
		},
	}
	change := review.Change{
		Standing:    review.Standing{Head: head, MergeBase: base, Target: "main"},
		Description: "Add an order total. Orders of ten or more items get 10 percent off.",
	}
	prepared, err := opening.Prepare(opening.Review{
		// A fresh first line makes this run's opening one no earlier run
		// stored, so what the second lens reuses, the first one stored.
		Notes:   []opening.Note{{Path: "AGENTS.md", Text: fmt.Sprintf("Conformance run %d.", time.Now().UnixNano())}},
		Listing: listing,
		Change:  change,
		Plan:    review.Plan{Intent: "Add an order total with a bulk discount.", Scope: review.ScopeDelta, Partitions: []review.Partition{partition}},
	}, opening.Partition{
		Plan:        partition,
		Diff:        patch,
		Orientation: []opening.Excerpt{{Ref: orientation, Lines: before}},
	})
	require.NoError(t, err)

	transcriptPath := filepath.Join(t.TempDir(), "review.jsonl")
	transcript, err := persona.CreateTranscriptFile(transcriptPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = transcript.Close() })
	t.Logf("transcript: %s", transcriptPath)

	runner := persona.NewRunner(provider, transcript, logging.Nop())
	// One after the other, so the first has stored the opening before the
	// second asks for it.
	for _, lens := range partition.Lenses {
		specialist := kit.NewSpecialist(reader, change, change.Standing.MergeBase, lens, partition.ID, "9c0d1e2f3a4b", nil, false, logging.Nop())
		specialist.Reads.Mark(prepared.Shown()...)
		task, err := prepared.Assignment(lens)
		require.NoError(t, err)

		result, err := runner.Run(ctx, persona.Assignment{
			Persona:       "specialist",
			Lens:          lens,
			Partition:     partition.ID,
			Model:         model.Name,
			Effort:        model.Effort,
			Charter:       charter.Specialists(),
			Opening:       prepared.Opening(),
			Task:          task,
			OutputCeiling: operatorSettings(t).Providers[model.Provider].MaxOutputTokens,
			Budget:        persona.Budget{Tokens: 200_000},
		}, specialist.Box)
		require.NoError(t, err)

		declared := specialist.Declarations.Declared(t.Context())
		t.Logf("%s, turns %d: fresh %d, stored %d, reused %d, output %d", lens,
			result.Turns, result.Usage.InputTokens, result.Usage.CacheWriteTokens, result.Usage.CachedTokens, result.Usage.OutputTokens)
		for _, finding := range declared.Findings {
			t.Logf("finding %s (%s) at %s:%d: %s", finding.ID, finding.Severity, finding.Anchor.Path, finding.Anchor.StartLine, finding.Substance.Problem)
		}
		for _, claim := range declared.Unsupported {
			t.Logf("refused claim: %s", claim.Substance.Problem)
		}

		assert.True(t, result.Finished, "%s fell short: %s", lens, result.Shortfall)
		if lens == review.LensCorrectness {
			assert.Positive(t, len(declared.Findings)+len(declared.Unsupported),
				"the planted issue should bring at least one call to record_finding")
		}
	}
	require.NoError(t, transcript.Close())

	// Endpoints that cache on their own report no writes, so only the reuse is
	// asserted. The tools and instructions may be reused from an earlier run,
	// so the first lens's first turn sets the floor; the second lens reusing
	// more than that floor can only be the opening the first one stored.
	turns := firstTurns(t, transcriptPath)
	assert.Greater(t, turns[opened{partition.ID, partition.Lenses[1]}].CachedTokens, turns[opened{partition.ID, partition.Lenses[0]}].CachedTokens,
		"the second lens reuses the opening the first one stored")
}

// The partition is empty for a re-check. One lens can have both in a review.
type opened struct {
	partition review.PartitionID
	lens      review.Lens
}

// Only the first turn shows whether the opening was reused. Later turns also
// reuse the conversation.
func firstTurns(t *testing.T, path string) map[opened]persona.Usage {
	t.Helper()
	turns := map[opened]persona.Usage{}
	for _, entry := range received(t, path) {
		if entry.Turn == 1 {
			t.Logf("%s %s %s, first turn: fresh %d, stored %d, reused %d",
				entry.Persona, entry.Partition, entry.Lens, entry.Usage.InputTokens, entry.Usage.CacheWriteTokens, entry.Usage.CachedTokens)
			turns[opened{entry.Partition, entry.Lens}] = *entry.Usage
		}
	}
	return turns
}

// The model's answers a transcript holds, each with what it used.
func received(t *testing.T, path string) []persona.Entry {
	t.Helper()
	file, err := os.Open(path)
	require.NoError(t, err)
	defer func() { _ = file.Close() }()

	var answers []persona.Entry
	lines := bufio.NewScanner(file)
	lines.Buffer(nil, 16<<20)
	for lines.Scan() {
		var entry persona.Entry
		require.NoError(t, json.Unmarshal(lines.Bytes(), &entry))
		if entry.Event == persona.EventReceived && entry.Usage != nil {
			answers = append(answers, entry)
		}
	}
	require.NoError(t, lines.Err())
	return answers
}
