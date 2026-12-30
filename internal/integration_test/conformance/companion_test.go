package conformance

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/persona/charter"
	"github.com/one-harsh/panel/internal/persona/kit"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
	"github.com/one-harsh/panel/internal/tools/files"
)

func TestConformanceCompanion_CodexExaminesTheDiscount(t *testing.T) {
	if os.Getenv("PANEL_CONFORMANCE") == "" {
		t.Skip("run with task test:conformance RUN=^TestConformanceCompanion_")
	}
	command := filepath.Join(t.TempDir(), "panel-codex")
	built, err := exec.Command("go", "build", "-o", command, "../../../cmd/panel-codex").CombinedOutput()
	require.NoError(t, err, string(built))
	const path = "pricing/pricing.go"
	ctx := t.Context()
	change := review.Change{
		Standing:    review.Standing{Head: "head", MergeBase: "base", Target: "main"},
		Description: "Give orders of ten or more items a 10 percent discount.",
	}
	partition := review.Partition{
		ID: "p1", Lenses: []review.Lens{review.LensCorrectness},
		Hunks:      []review.Hunk{{Path: path, NewStart: 9, NewLines: 9}},
		Assessment: review.Assessment{Questions: []string{"Does Total apply the discount at the promised boundary?"}},
	}
	prepared, err := opening.Prepare(opening.Review{
		Change: change, Plan: review.Plan{Scope: review.ScopeDelta, Partitions: []review.Partition{partition}},
	}, opening.Partition{Plan: partition})
	require.NoError(t, err)
	task, err := prepared.Assignment(review.LensCorrectness)
	require.NoError(t, err)
	reader := repository.NewMockReader(t)
	reader.EXPECT().File(ctx, change.Standing.Head, path).Return([]byte(pricingChange), nil).Maybe()
	reader.EXPECT().File(ctx, change.Standing.MergeBase, path).Return([]byte(pricingBase), nil).Maybe()
	reader.EXPECT().File(ctx, mock.Anything, mock.Anything).Return(nil, repository.ErrNotFound).Maybe()
	specialist := kit.NewSpecialist(reader, change, change.Standing.MergeBase, review.LensCorrectness, partition.ID, "9c0d1e2f3a4b", nil, false, logging.Nop())
	specialist.Reads.Mark(prepared.Shown()...)
	tree := files.New(reader, tools.Trees{Standing: change.Standing, Base: change.Standing.MergeBase}, specialist.Reads)
	box := tools.NewBox([]tools.Tool{
		tree.ReadFile(), specialist.Declarations.RecordFinding(review.LensCorrectness, partition.ID), specialist.Declarations.Finish(),
	}, specialist.Declarations.Finished)
	runner := persona.Companion{Command: command, Logger: logging.Nop()}
	result, err := runner.Run(ctx, persona.Assignment{
		Persona: "specialist", Lens: review.LensCorrectness, Partition: partition.ID,
		Model: "gpt-6.2-sol", Effort: "medium", Charter: charter.Specialists(),
		Opening: prepared.Opening(), Task: task,
		Budget: persona.Budget{Tokens: 150000, Until: time.Now().Add(5 * time.Minute)},
	}, box)
	require.NoError(t, err)
	t.Logf("fresh %d, stored %d, reused %d, output %d", result.Usage.InputTokens, result.Usage.CacheWriteTokens, result.Usage.CachedTokens, result.Usage.OutputTokens)
	require.True(t, result.Finished, result.Shortfall)
	require.True(t, box.Finished())
	require.Positive(t, result.Usage.OutputTokens)
	require.True(t, specialist.Reads.Covers(review.CodeRef{Path: path, StartLine: 13, EndLine: 13, At: review.SideHead}))
	findings := specialist.Declarations.Declared(ctx).Findings
	for _, finding := range findings {
		t.Logf("%s %s:%d-%d: %s Remedy: %s", finding.Severity, finding.Anchor.Path,
			finding.Anchor.StartLine, finding.Anchor.EndLine, finding.Substance.Problem, finding.Substance.Remedy)
	}
	require.True(t, slices.ContainsFunc(findings, func(finding review.Finding) bool {
		return finding.Severity == review.SeverityBlocking && finding.Anchor.Path == path &&
			finding.Anchor.StartLine <= 13 && finding.Anchor.EndLine >= 13 &&
			strings.Contains(finding.Substance.Remedy, ">=")
	}), "expected a blocking finding correcting the discount boundary")
}
