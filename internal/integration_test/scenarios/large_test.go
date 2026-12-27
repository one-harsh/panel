package scenarios

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/frontend/cli"
	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func reviewLarge(t *testing.T, fixture *integration_test.Repository, m *integration_test.Model, args ...string) (review.Artifact, surfacev1.Publication) {
	t.Helper()
	t.Chdir(fixture.Dir)
	settingsPath, _ := operatorSettings(t)
	launcher, surface := publishedTo(t)
	artifactPath := filepath.Join(t.TempDir(), "review.json")
	var stderr bytes.Buffer
	code := cli.RunWith("v1", append([]string{"review", "--settings", settingsPath, "--artifact", artifactPath}, args...), &bytes.Buffer{}, &stderr, wired(m.Provider, launcher))
	require.Equal(t, 0, code, stderr.String())
	return writtenArtifact(t, artifactPath), surface.publication()
}

// A table of so many rows, every twentieth one holding the value given.
func table(rows int, value string) string {
	var b strings.Builder
	for row := range rows {
		if row%20 == 10 {
			fmt.Fprintf(&b, "row %05d of the table, %s\n", row, value)
		} else {
			fmt.Fprintf(&b, "row %05d of the table, as it always was\n", row)
		}
	}
	return b.String()
}

// The feature branch with more on it than its Scout can read whole: three new
// tables, and an edit of sixty blocks to one that was there.
func largeBranch(t *testing.T, onMain map[string]string) *integration_test.Repository {
	t.Helper()
	files := map[string]string{"data/edited.txt": table(1_200, "before")}
	for path, content := range onMain {
		files[path] = content
	}
	fixture := featureBranchOff(t, files)
	fixture.Write("data/edited.txt", table(1_200, "after"))
	for _, name := range []string{"a", "b", "c"} {
		fixture.Write("data/"+name+".txt", table(3_000, "new"))
	}
	fixture.Commit("Add the tables")
	return fixture
}

// A plan of one partition for each group of blocks, every lens on each.
func placing(groups ...string) inference.Response {
	var partitions []string
	for _, group := range groups {
		partitions = append(partitions, `{"hunks":["`+group+`"],"questions":["Is it right?"],"lenses":["correctness","security","intent_and_scope","tests"],"skips":[]}`)
	}
	return integration_test.Call("submit_plan", `{"intent":"Add the tables.","risks":[],"partitions":[`+strings.Join(partitions, ",")+
		`],"generated":[{"path":"gen/x_pb2.py","decision":"review"}]}`)
}

func placed(plan review.Plan) map[string]int {
	hunks := map[string]int{}
	for _, partition := range plan.Partitions {
		for _, hunk := range partition.Hunks {
			hunks[hunk.Path]++
		}
	}
	return hunks
}

// The Scout plans a change too large to read whole from a map, reading the
// blocks its plan needs, and every hunk is placed; the Specialists are then
// given their own partitions whole.
func TestLarge_AChangeTooLargeToReadWholeIsPlannedFromAMap(t *testing.T) {
	fixture := largeBranch(t, nil)
	var read string
	m := integration_test.NewModel(t, integration_test.Script{Scout: func(turn integration_test.Turn) inference.Response {
		if turn.Number == 1 {
			return integration_test.Call("read_blocks", `{"blocks":["h1","h5-h6"]}`)
		}
		read = turn.Request.Messages[len(turn.Request.Messages)-1].Content[0].ToolResult.Content
		return placing("h1", "h2", "h3-h4", "h5-h64", "h65-h67")
	}})

	artifact, published := reviewLarge(t, fixture, m)

	shown := openingOf(m.ScoutRequests()[0])
	assert.Contains(t, shown, "\n[h1] app/orders.py +2 -1, blocks: 1\n  [h1] @@ -1,2 +1,3 @@ +2 -1\n[h2] data/a.txt (added) +3000 -0, blocks: 1\n")
	assert.Contains(t, shown, "\n[h5-h64] data/edited.txt +60 -60, blocks: 60\n[h66] proto/x.proto")
	assert.NotContains(t, shown, `kind="diff"`)
	assert.Contains(t, read, "+++ b/app/orders.py\n[h1]\n@@ -1,2 +1,3 @@\n def total(price, quantity):\n-    return price * quantity\n")
	assert.Contains(t, read, "+++ b/data/edited.txt\n[h5]\n@@ -8,7 +8,7 @@")

	assert.Equal(t, map[string]int{"app/orders.py": 1, "data/a.txt": 1, "data/b.txt": 1, "data/c.txt": 1, "data/edited.txt": 60,
		"gen/x_pb2.py": 1, "proto/x.proto": 1, "tests/test_orders.py": 1}, placed(artifact.Plan))
	first := openingOf(m.Requests(integration_test.LensTask(review.LensCorrectness, "p1"))[0])
	assert.Contains(t, first, "+    amount = price * quantity")
	assert.NotContains(t, first, "row 00000 of the table", "a lens is given only its partition's diff")
	assert.Equal(t, review.OutcomeApprovableClean, artifact.Verdict.Outcome)
	assert.Equal(t, surfacev1.OutcomeApprovableClean, published.Verdict.Outcome)
	assert.Empty(t, published.Shortfalls)

	lens := openingOf(m.Requests(integration_test.LensTask(review.LensCorrectness, "p4"))[0])
	assert.Equal(t, 60, strings.Count(lens, ", after\n"), "a partition is given whole")
	assert.NotContains(t, lens, "amount = price")
	assert.Equal(t, 1, strings.Count(lens, "\n  data/edited.txt"), "the plan names each file once, not each hunk")
}

func TestLarge_ABlockTooLargeForASpecialistIsListedAsNotExamined(t *testing.T) {
	fixture := featureBranch(t)
	fixture.Write("data/big.txt", table(12_000, "new"))
	fixture.Commit("Add a large table")
	m := integration_test.NewModel(t, integration_test.Script{Scout: func(integration_test.Turn) inference.Response { return placing("h1", "h2", "h3-h5") }})

	artifact, published := reviewLarge(t, fixture, m)

	require.Len(t, artifact.Coverage.Shortfalls, 4, "each lens that could not examine it")
	require.Len(t, published.Shortfalls, 4)
	for i, shortfall := range artifact.Coverage.Shortfalls {
		assert.Equal(t, []review.Hunk{{Path: "data/big.txt", NewStart: 1, NewLines: 12_000}}, shortfall.Hunks)
		assert.Contains(t, shortfall.Reason, fmt.Sprintf("over the %d KiB of diff", tools.MaxPartitionBytes>>10))
		assert.Equal(t, shortfall.Reason, published.Shortfalls[i].Reason)
	}
	assert.Equal(t, review.OutcomeIncomplete, artifact.Verdict.Outcome)
	assert.Equal(t, surfacev1.OutcomeIncomplete, published.Verdict.Outcome)
	assert.Empty(t, m.Requests(integration_test.LensTask(review.LensCorrectness, "p2")))
	assert.NotEmpty(t, m.Requests(integration_test.LensTask(review.LensCorrectness, "p3")), "the rest is examined")
}

// Nothing is silently lost: a change too large to plan is published, never as
// approvable, with every changed hunk listed.
func TestLarge_AChangeTooLargeToPlanIsPublishedWithEveryHunkNotExamined(t *testing.T) {
	fixture := featureBranch(t)
	changed := []review.Hunk{
		{Path: "app/orders.py", OldStart: 2, OldLines: 1, NewStart: 2, NewLines: 2}, {Path: "gen/x_pb2.py", NewStart: 1, NewLines: 2},
		{Path: "proto/x.proto", OldStart: 1, NewStart: 2, NewLines: 1}, {Path: "tests/test_orders.py", NewStart: 1, NewLines: 2},
	}
	for i := range 400 {
		path := fmt.Sprintf("%s%04d.txt", strings.Repeat(strings.Repeat("d", 250)+"/", 3), i)
		fixture.Write(path, "one line\n")
		changed = append(changed, review.Hunk{Path: path, NewStart: 1, NewLines: 1})
	}
	fixture.Commit("Import the files")
	m := integration_test.NewModel(t, integration_test.Script{})

	artifact, published := reviewLarge(t, fixture, m)

	assert.Empty(t, m.ScoutRequests(), "no persona runs")
	require.Len(t, artifact.Coverage.Shortfalls, 1)
	assert.Contains(t, artifact.Coverage.Shortfalls[0].Reason, "the change is too large to plan: ")
	assert.ElementsMatch(t, changed, artifact.Coverage.Shortfalls[0].Hunks)
	assert.Equal(t, review.OutcomeIncomplete, artifact.Verdict.Outcome)
	assert.Equal(t, surfacev1.OutcomeIncomplete, published.Verdict.Outcome)
	require.Len(t, published.Shortfalls, 1)
	assert.Equal(t, artifact.Coverage.Shortfalls[0].Reason, published.Shortfalls[0].Reason)
	var listed []review.Hunk
	for _, hunk := range published.Shortfalls[0].Hunks {
		listed = append(listed, review.Hunk{Path: hunk.Path, OldStart: hunk.OldStart, OldLines: hunk.OldLines, NewStart: hunk.NewStart, NewLines: hunk.NewLines})
	}
	assert.ElementsMatch(t, changed, listed)
}

// The Scout is told of a file the change marks as generated without its diff,
// so one of any size leaves the change read whole, and is examined when the
// Scout has it reviewed.
func TestLarge_AMarkedFileInAChangeReadWholeIsExaminedWhateverItsSize(t *testing.T) {
	fixture := featureBranch(t)
	fixture.Write("gen/big_pb2.py", "# Generated by the protocol buffer compiler.  DO NOT EDIT!\n"+table(12_000, "new"))
	fixture.Commit("Generate a large client")
	m := integration_test.NewModel(t, integration_test.Script{})

	artifact, published := reviewLarge(t, fixture, m)

	assert.Contains(t, openingOf(m.ScoutRequests()[0]), `kind="diff"`)
	assert.Contains(t, openingOf(m.Requests(integration_test.LensTask(review.LensCorrectness, "p1"))[0]), "+row 11999 of the table")
	assert.Empty(t, artifact.Coverage.Shortfalls)
	assert.Equal(t, surfacev1.OutcomeApprovableClean, published.Verdict.Outcome)
}

func TestLarge_ANarrowedReReviewExaminesOnlyWhatChanged(t *testing.T) {
	fixture := largeBranch(t, nil)
	first, _ := reviewLarge(t, fixture, integration_test.NewModel(t, integration_test.Script{
		Scout: func(integration_test.Turn) inference.Response { return placing("h1-h2", "h3-h4", "h5-h67") }}))
	require.Equal(t, review.OutcomeApprovableClean, first.Verdict.Outcome)
	encoded, err := json.Marshal(first)
	require.NoError(t, err)
	firstPath := filepath.Join(t.TempDir(), "first.json")
	require.NoError(t, os.WriteFile(firstPath, encoded, 0o600))
	fixture.Write("app/orders.py", "def total(price, quantity):\n    amount = price * quantity\n    return amount  # named\n")
	fixture.Commit("Say the amount is named")
	m := integration_test.NewModel(t, integration_test.Script{Scout: func(integration_test.Turn) inference.Response { return placing("h1") }})

	second, published := reviewLarge(t, fixture, m, "--previous", firstPath)

	scout := m.ScoutRequests()[0]
	assert.Contains(t, openingOf(scout), `kind="map"`)
	assert.Contains(t, scout.Messages[0].Content[0].Text, opening.UnchangedLine+"h2-h67.")
	assert.Equal(t, review.ScopeDelta, second.Plan.Scope)
	assert.Equal(t, map[string]int{"app/orders.py": 1}, placed(second.Plan))
	assert.Len(t, second.Plan.ExaminedEarlier, 66)
	assert.Equal(t, surfacev1.OutcomeApprovableClean, published.Verdict.Outcome)
}

// Files left out are listed to the Scout by directory, so a vendored tree
// beside a large change leaves room to plan it, and each is still published
// as left out.
func TestLarge_AVendoredTreeBesideALargeChangeLeavesRoomToPlan(t *testing.T) {
	fixture := largeBranch(t, map[string]string{".panel.yaml": "version: 1\nexclude:\n  - {paths: [\"vendor/**\"], reason: vendored}\n"})
	const files = 350
	dir := "vendor/" + strings.Repeat(strings.Repeat("v", 200)+"/", 3)
	for i := range files {
		fixture.Write(fmt.Sprintf("%s%04d.txt", dir, i), "one line\n")
	}
	fixture.Commit("Vendor the library")
	m := integration_test.NewModel(t, integration_test.Script{
		Scout: func(integration_test.Turn) inference.Response { return placing("h1-h2", "h3-h4", "h5-h67") },
		Lens: func(lens review.Lens, partition review.PartitionID, _ integration_test.Turn) inference.Response {
			if lens == review.LensCorrectness && partition == "p1" {
				return found("advisory", "app/orders.py", 1, 3)
			}
			return integration_test.Call("finish", `{}`)
		},
	})

	artifact, published := reviewLarge(t, fixture, m)

	const listed = "/ (350 files): excluded by the repository's rules"
	assert.Contains(t, openingOf(m.ScoutRequests()[0]), listed)
	assert.Contains(t, openingOf(m.Requests(integration_test.LensTask(review.LensTests, "p1"))[0]), listed)
	composed := openingOf(m.Requests(integration_test.SynthesizerTask)[0])
	assert.Contains(t, composed, listed)
	assert.Equal(t, 1, strings.Count(composed, "\n  data/edited.txt"), "the Synthesizer's plan names each file once, not each hunk")
	assert.Equal(t, review.OutcomeApprovableWithAdvisories, artifact.Verdict.Outcome)
	assert.Len(t, artifact.Plan.Excluded, files)
	assert.Equal(t, surfacev1.OutcomeApprovableWithAdvisories, published.Verdict.Outcome)
	assert.Len(t, published.Excluded, files)
}
