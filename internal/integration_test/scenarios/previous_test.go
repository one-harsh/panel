package scenarios

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/frontend/cli"
	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/review"
)

// The feature branch, reviewed once at its first commit, then moved on by a
// second, with the previous review's artifact holding the findings given.
func reviewedThenMoved(t *testing.T, findings func(earlier string) []review.Finding) (*integration_test.Repository, string, string) {
	t.Helper()
	fixture := featureBranch(t)
	earlier := fixture.Git("rev-parse", "HEAD")
	fixture.Write("app/orders.py", "def total(price, quantity):\n    amount = price * quantity\n    return amount  # named\n")
	fixture.Commit("Say the amount is named")
	top, err := filepath.EvalSymlinks(fixture.Dir)
	require.NoError(t, err)
	previous := review.Artifact{
		Version: review.ArtifactVersion,
		Change: review.Change{Repository: filepath.Base(top), Description: "Name the amount",
			Standing: review.Standing{Head: review.Revision(earlier), MergeBase: review.Revision(fixture.Git("rev-parse", "main")), Target: "main"}},
		Findings: findings(earlier),
	}
	encoded, err := json.Marshal(previous)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "previous.json")
	require.NoError(t, os.WriteFile(path, encoded, 0o600))
	return fixture, earlier, path
}

func unrounded(id string, severity review.Severity) review.Finding {
	return review.Finding{
		ID: review.FindingID(id), Lens: review.LensCorrectness, Severity: severity,
		Anchor:    review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 2, EndLine: 3},
		Substance: review.Substance{Problem: "The amount is not rounded.", Impact: "Totals drift.", Remedy: "Round it."},
		Citations: []review.CodeRef{{Path: "app/orders.py", StartLine: 1, EndLine: 3}},
	}
}

func writtenArtifact(t *testing.T, path string) review.Artifact {
	t.Helper()
	written, err := os.ReadFile(path)
	require.NoError(t, err)
	var artifact review.Artifact
	require.NoError(t, json.Unmarshal(written, &artifact))
	return artifact
}

// A second review carries every earlier finding, shows a lens the open one
// in its partition and not the one fixed, and folds a repeat of the open one
// into it, so the review shows that issue once, under its earlier id.
func TestPrevious_ASecondReviewCarriesEarlierFindingsAndFoldsARepeatIntoTheOpenOne(t *testing.T) {
	var open, fixed review.Finding
	fixture, earlier, previousPath := reviewedThenMoved(t, func(earlier string) []review.Finding {
		open = unrounded(earlier[:7]+"-p1-correctness-1", review.SeverityAdvisory)
		fixed = review.Finding{
			ID: review.FindingID(earlier[:7] + "-p1-tests-1"), Lens: review.LensTests, Severity: review.SeverityAdvisory,
			Anchor:    review.Anchor{Kind: review.AnchorFile, Path: "tests/test_orders.py"},
			Substance: review.Substance{Problem: "Rounding is not tested.", Impact: "It can regress.", Remedy: "Test it."},
			Citations: []review.CodeRef{{Path: "tests/test_orders.py", StartLine: 1, EndLine: 2}},
			Closure:   &review.Closure{Cause: review.ClosureFixed, At: review.Revision(earlier)},
		}
		return []review.Finding{open, fixed}
	})
	now := fixture.Git("rev-parse", "HEAD")
	repeat := review.FindingID(now[:7] + "-p1-correctness-1")
	m := integration_test.NewModel(t, integration_test.Script{
		Lens: func(lens review.Lens, _ review.PartitionID, _ integration_test.Turn) inference.Response {
			if lens == review.LensCorrectness {
				return found("advisory", "app/orders.py", 1, 3)
			}
			return integration_test.Call("finish", `{}`)
		},
		Synthesizer: func(integration_test.Turn) inference.Response {
			return integration_test.Call("submit_review", `{"merges":[{"findings":["`+string(open.ID)+`","`+string(repeat)+`"],"lead":"`+string(open.ID)+`"}],`+
				`"summary":"The amount is still not rounded."}`)
		},
	})
	settingsPath, _ := operatorSettings(t)
	artifactPath := filepath.Join(t.TempDir(), "review.json")
	launcher, terminal := publishedTo(t)
	t.Chdir(fixture.Dir)
	var stderr bytes.Buffer

	code := cli.RunWith("v1", []string{"review", "--settings", settingsPath, "--previous", previousPath, "--artifact", artifactPath}, &bytes.Buffer{}, &stderr,
		wired(m.Provider, launcher))

	require.Equal(t, 0, code, stderr.String())
	artifact := writtenArtifact(t, artifactPath)
	require.NotEqual(t, earlier[:7], now[:7])
	require.Len(t, artifact.Findings, 2, "the repeat stands only inside the earlier finding")
	folded := artifact.Findings[0]
	assert.Equal(t, open.ID, folded.ID, "the earlier finding keeps its id")
	assert.Equal(t, open.Substance, folded.Substance)
	var members []review.FindingID
	for _, origin := range folded.MergedFrom {
		members = append(members, origin.ID)
	}
	assert.Equal(t, []review.FindingID{open.ID, repeat}, members, "the repeat is a member of the earlier finding")
	assert.Equal(t, fixed, artifact.Findings[1], "a closed finding is carried with its closure intact")
	assert.Equal(t, review.OutcomeApprovableWithAdvisories, artifact.Verdict.Outcome, "the open earlier finding counts; the fixed one does not")
	assert.Empty(t, artifact.Coverage.Shortfalls)

	requests := m.Requests(integration_test.LensTask(review.LensCorrectness, "p1"))
	require.NotEmpty(t, requests)
	var opening strings.Builder
	for _, segment := range requests[0].Opening {
		opening.WriteString(segment.Text)
	}
	assert.Contains(t, opening.String(), `<material kind="earlier_finding">`+"\n"+string(open.ID)+" (correctness, advisory)\nAt: app/orders.py, lines 2–3\nStatus: open\n")
	assert.NotContains(t, opening.String(), string(fixed.ID), "a finding closed as fixed reaches no persona")

	shown := 0
	for _, finding := range terminal.publication().Findings {
		assert.NotEqual(t, string(repeat), finding.ID, "the repeat is not published on its own")
		if finding.ID == string(open.ID) {
			shown++
		}
	}
	assert.Equal(t, 1, shown, "the merged finding is published once")
}

// Carried open findings stand as findings of this review: with nothing new
// found, an earlier blocking finding still blocks, and with nothing to merge
// no Synthesizer runs.
func TestPrevious_AnEarlierOpenFindingStillDecidesTheVerdict(t *testing.T) {
	var open review.Finding
	fixture, _, previousPath := reviewedThenMoved(t, func(earlier string) []review.Finding {
		open = unrounded(earlier[:7]+"-p1-correctness-1", review.SeverityBlocking)
		return []review.Finding{open}
	})
	m := integration_test.NewModel(t, integration_test.Script{})
	settingsPath, _ := operatorSettings(t)
	artifactPath := filepath.Join(t.TempDir(), "review.json")
	launcher, terminal := publishedTo(t)
	t.Chdir(fixture.Dir)
	var stderr bytes.Buffer

	code := cli.RunWith("v1", []string{"review", "--settings", settingsPath, "--previous", previousPath, "--artifact", artifactPath}, &bytes.Buffer{}, &stderr,
		wired(m.Provider, launcher))

	require.Equal(t, 0, code, stderr.String())
	artifact := writtenArtifact(t, artifactPath)
	assert.Equal(t, []review.Finding{open}, artifact.Findings)
	assert.Equal(t, review.OutcomeBlocked, artifact.Verdict.Outcome)
	assert.Len(t, m.Requests(integration_test.SynthesizerTask), 1, "an earlier open finding alone is still summarized")
	assert.Len(t, terminal.publication().Findings, 1)
}

// An author's word alone never clears the way to approval: an earlier
// blocking finding carried as accepted without Panel concurring blocks no
// longer, and the rules hand the change to a person.
func TestPrevious_ABlockerAcceptedWithoutConcurrenceNeedsAPerson(t *testing.T) {
	fixture, _, previousPath := reviewedThenMoved(t, func(earlier string) []review.Finding {
		accepted := unrounded(earlier[:7]+"-p1-correctness-1", review.SeverityBlocking)
		accepted.Closure = &review.Closure{Cause: review.ClosureAccepted, By: "the author"}
		return []review.Finding{accepted}
	})
	m := integration_test.NewModel(t, integration_test.Script{})
	settingsPath, _ := operatorSettings(t)
	artifactPath := filepath.Join(t.TempDir(), "review.json")
	launcher, _ := publishedTo(t)
	t.Chdir(fixture.Dir)
	var stderr bytes.Buffer

	code := cli.RunWith("v1", []string{"review", "--settings", settingsPath, "--previous", previousPath, "--artifact", artifactPath}, &bytes.Buffer{}, &stderr,
		wired(m.Provider, launcher))

	require.Equal(t, 0, code, stderr.String())
	artifact := writtenArtifact(t, artifactPath)
	assert.Equal(t, review.OutcomeNeedsPerson, artifact.Verdict.Outcome)
	assert.True(t, slices.ContainsFunc(artifact.Risks, func(r review.RiskFlag) bool { return r.Category == "accepted_without_concurrence" }))
}

// What Panel cannot read is never taken as absent, and a review of another
// repository cannot stand for this one's: either is misuse, said before
// anything is spent on the model.
func TestPrevious_APreviousReviewThatCannotStandForThisOnesIsMisuse(t *testing.T) {
	t.Run("not an artifact", func(t *testing.T) {
		fixture := featureBranch(t)
		broken := filepath.Join(t.TempDir(), "previous.json")
		require.NoError(t, os.WriteFile(broken, []byte("not json"), 0o600))
		settingsPath, _ := operatorSettings(t)
		t.Chdir(fixture.Dir)
		var stderr bytes.Buffer

		code := cli.RunWith("v1", []string{"review", "--settings", settingsPath, "--previous", broken}, &bytes.Buffer{}, &stderr,
			wired(inference.NewMockProvider(t), cli.NewMockLauncher(t)))

		assert.Equal(t, 2, code)
		assert.Contains(t, stderr.String(), "panel: the previous review, "+broken+", is not an artifact")
	})
	t.Run("another repository", func(t *testing.T) {
		fixture, _, previousPath := reviewedThenMoved(t, func(string) []review.Finding { return nil })
		var previous review.Artifact
		content, err := os.ReadFile(previousPath)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(content, &previous))
		previous.Change.Repository = "elsewhere"
		content, err = json.Marshal(previous)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(previousPath, content, 0o600))
		settingsPath, _ := operatorSettings(t)
		launcher, terminal := publishedTo(t)
		t.Chdir(fixture.Dir)
		var stderr bytes.Buffer

		code := cli.RunWith("v1", []string{"review", "--settings", settingsPath, "--previous", previousPath}, &bytes.Buffer{}, &stderr,
			wired(inference.NewMockProvider(t), launcher))

		assert.Equal(t, 2, code)
		assert.Contains(t, stderr.String(), "panel: convener: the previous review cannot be carried: it is a review of elsewhere, not of ")
		assert.Empty(t, terminal.published)
	})
}
