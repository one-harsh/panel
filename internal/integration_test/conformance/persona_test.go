package conformance

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools/kit"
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

const specialistCharter = `You are a Specialist on a code review, examining one partition of a change through the correctness lens: does the code do what it claims, for every input it can receive?

Use your read tools to read whatever you need beyond the diff. Record each problem you find with record_finding, citing only lines you have read. Then call finish, whether or not you found anything. Only what you record counts; text you write outside a tool call is discarded.`

// The first time the tools reach a model: a Specialist reads, declares
// through its tools, and ends by finishing.
func TestConformance_ASpecialistExaminesAChangeAndFinishes(t *testing.T) {
	provider, model := configuredProvider(t)
	ctx := t.Context()

	fixture := integration_test.NewRepository(t)
	fixture.Write("pricing/pricing.go", pricingBase)
	base := review.Revision(fixture.Commit("base"))
	fixture.Write("pricing/pricing.go", pricingChange)
	head := review.Revision(fixture.Commit("Add an order total with a bulk discount"))

	reader := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())
	diff, err := reader.Diff(ctx, base, head, nil)
	require.NoError(t, err)
	hunks, err := reader.Hunks(ctx, base, head)
	require.NoError(t, err)

	standing := review.Standing{Head: head, MergeBase: base, Target: "main"}
	specialist := kit.NewSpecialist(reader, standing, review.LensCorrectness, "p1", logging.Nop())
	// The diff shows the lines a hunk removed as well as those it added.
	for _, hunk := range hunks {
		if hunk.NewLines > 0 {
			specialist.Reads.Mark(review.CodeRef{Path: hunk.Path, StartLine: hunk.NewStart, EndLine: hunk.NewStart + hunk.NewLines - 1})
		}
		if hunk.OldLines > 0 {
			specialist.Reads.Mark(review.CodeRef{
				Path: hunk.Path, StartLine: hunk.OldStart, EndLine: hunk.OldStart + hunk.OldLines - 1, At: review.SideMergeBase,
			})
		}
	}

	transcriptPath := filepath.Join(t.TempDir(), "review.jsonl")
	transcript, err := persona.CreateTranscriptFile(transcriptPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = transcript.Close() })

	shared := strings.Join([]string{
		"The change's description: Add an order total. Orders of ten or more items get 10 percent off.",
		"The partition's diff, head against merge base:\n\n" + diff,
	}, "\n\n")
	result, err := persona.NewRunner(provider, transcript, logging.Nop()).Run(ctx, persona.Assignment{
		Persona:   "specialist",
		Lens:      review.LensCorrectness,
		Partition: "p1",
		Model:     model,
		Opening: []inference.Segment{
			{Text: shared, Shared: true},
			{Text: specialistCharter},
		},
		Task:            "Examine partition p1 through the correctness lens.",
		MaxOutputTokens: 16_000,
		Budget:          persona.Budget{Tokens: 200_000, Turns: 12},
	}, specialist.Box)
	require.NoError(t, err)

	declared := specialist.Declarations.Declared()
	t.Logf("transcript: %s", transcriptPath)
	t.Logf("turns %d: fresh %d, stored %d, reused %d, output %d",
		result.Turns, result.Usage.InputTokens, result.Usage.CacheWriteTokens, result.Usage.CachedTokens, result.Usage.OutputTokens)
	for _, finding := range declared.Findings {
		t.Logf("finding %s (%s) at %s:%d: %s", finding.ID, finding.Severity, finding.Anchor.Path, finding.Anchor.StartLine, finding.Substance.Problem)
	}
	for _, claim := range declared.Unsupported {
		t.Logf("refused claim: %s", claim.Substance.Problem)
	}

	assert.True(t, result.Finished, "shortfall: %s", result.Shortfall)
	assert.Positive(t, len(declared.Findings)+len(declared.Unsupported),
		"the planted issue should bring at least one call to record_finding")
}
