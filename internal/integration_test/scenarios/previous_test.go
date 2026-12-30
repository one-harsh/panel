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
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/review"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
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

// The finding as a re-check left it, standing and answered for at this head.
func stillHolding(finding review.Finding, at string) review.Finding {
	finding.Rechecks = []review.Recheck{{Lens: finding.Lens, Result: review.RecheckHolds, Reason: integration_test.StillThere, At: review.Revision(at)}}
	return finding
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
	fixture, _, previousPath := reviewedThenMoved(t, func(earlier string) []review.Finding {
		open = unrounded(earlier[:7]+"-p1-correctness-2", review.SeverityAdvisory)
		fixed = review.Finding{
			ID: review.FindingID(earlier[:7] + "-p1-tests-1"), Lens: review.LensTests, Severity: review.SeverityAdvisory,
			Anchor:    review.Anchor{Kind: review.AnchorFile, Path: "tests/test_orders.py"},
			Substance: review.Substance{Problem: "Rounding is not tested.", Impact: "It can regress.", Remedy: "Test it."},
			Citations: []review.CodeRef{{Path: "tests/test_orders.py", StartLine: 1, EndLine: 2}},
			Closure:   &review.Closure{Cause: review.ClosureFixed, At: review.Revision(earlier)},
		}
		return []review.Finding{open, fixed}
	})
	var repeat string
	m := integration_test.NewModel(t, integration_test.Script{
		Lens: func(lens review.Lens, _ review.PartitionID, _ integration_test.Turn) inference.Response {
			if lens == review.LensCorrectness {
				return found("advisory", "app/orders.py", 1, 3)
			}
			return integration_test.Call("finish", `{}`)
		},
		Synthesizer: func(turn integration_test.Turn) inference.Response {
			repeat = minted(turn, "p1-correctness-1")
			return integration_test.Call("submit_review", `{"merges":[{"findings":["`+string(open.ID)+`","`+repeat+`"],"lead":"`+string(open.ID)+`"}],`+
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
	require.Len(t, artifact.Findings, 2, "the repeat stands only inside the earlier finding")
	folded := artifact.Findings[0]
	assert.Equal(t, open.ID, folded.ID, "the earlier finding keeps its id")
	assert.Equal(t, open.Substance, folded.Substance)
	var members []review.FindingID
	for _, origin := range folded.MergedFrom {
		members = append(members, origin.ID)
	}
	assert.Equal(t, []review.FindingID{open.ID, review.FindingID(repeat)}, members, "the repeat is a member of the earlier finding")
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
	assert.NotContains(t, opening.String(), string(fixed.ID), "a finding closed as fixed reaches no lens")

	shown := 0
	for _, finding := range terminal.publication().Findings {
		assert.NotEqual(t, repeat, finding.ID, "the repeat is not published on its own")
		if finding.ID == string(open.ID) {
			shown++
		}
	}
	assert.Equal(t, 1, shown, "the merged finding is published once")
}

// An earlier finding whose lead points outside the partition is shown there
// for its member's file, and a new finding in that file joins it with its own
// place.
func TestPrevious_AFindingMergedAcrossFilesIsShownForEachAndPublishedWithEveryPlace(t *testing.T) {
	const invoice = "app/invoice.py"
	var open review.Finding
	fixture, _, previousPath := reviewedThenMoved(t, func(earlier string) []review.Finding {
		open = unrounded(earlier[:7]+"-p1-correctness-1", review.SeverityAdvisory)
		member := review.Origin{ID: review.FindingID(earlier[:7] + "-p1-tests-1"), Lens: review.LensTests, Severity: open.Severity, Anchor: open.Anchor, Substance: open.Substance}
		open.Anchor = review.Anchor{Kind: review.AnchorFile, Path: invoice}
		open.MergedFrom = []review.Origin{{ID: open.ID, Lens: open.Lens, Severity: open.Severity, Anchor: open.Anchor, Substance: open.Substance}, member}
		return []review.Finding{open}
	})
	m := integration_test.NewModel(t, integration_test.Script{
		Lens: func(lens review.Lens, _ review.PartitionID, _ integration_test.Turn) inference.Response {
			if lens == review.LensSecurity {
				return found("blocking", "app/orders.py", 1, 3)
			}
			return integration_test.Call("finish", `{}`)
		},
		Synthesizer: func(turn integration_test.Turn) inference.Response {
			return integration_test.Call("submit_review", `{"merges":[{"findings":["`+string(open.ID)+`","`+minted(turn, "p1-security-1")+`"],"lead":"`+string(open.ID)+`"}],`+
				`"summary":"The amount is still not rounded."}`)
		},
	})
	settingsPath, _ := operatorSettings(t)
	launcher, terminal := publishedTo(t)
	t.Chdir(fixture.Dir)
	var stderr bytes.Buffer

	code := cli.RunWith("v1", []string{"review", "--settings", settingsPath, "--previous", previousPath}, &bytes.Buffer{}, &stderr, wired(m.Provider, launcher))

	require.Equal(t, 0, code, stderr.String())
	requests := m.Requests(integration_test.LensTask(review.LensSecurity, "p1"))
	require.NotEmpty(t, requests)
	assert.Contains(t, openingOf(requests[0]), `<material kind="earlier_finding">`+"\n"+string(open.ID))
	assert.Len(t, m.Requests(integration_test.SynthesizerTask), 1, "the merge is accepted the first time")
	published := terminal.publication()
	require.Len(t, published.Findings, 1)
	assert.Equal(t, surfacev1.FindingSeverityBlocking, published.Findings[0].Severity)
	assert.Equal(t, invoice, *published.Findings[0].Anchor.Path)
	var places []string
	for _, origin := range published.Findings[0].MergedFrom {
		places = append(places, *origin.Anchor.Path)
	}
	assert.Equal(t, []string{invoice, "app/orders.py", "app/orders.py"}, places)
}

// A finding an earlier review closed as fixed is published apart from the
// open ones, with its cause and the head its closure counted at.
func TestPrevious_AFindingClosedAsFixedIsPublishedApartFromTheOpenOnes(t *testing.T) {
	var open, fixed review.Finding
	fixture, earlier, previousPath := reviewedThenMoved(t, func(earlier string) []review.Finding {
		open = unrounded(earlier[:7]+"-p1-correctness-1", review.SeverityAdvisory)
		fixed = unrounded(earlier[:7]+"-p1-correctness-2", review.SeverityBlocking)
		fixed.Closure = &review.Closure{Cause: review.ClosureFixed, At: review.Revision(earlier)}
		return []review.Finding{open, fixed}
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
	assert.Equal(t, []review.Finding{stillHolding(open, fixture.Git("rev-parse", "HEAD")), fixed}, writtenArtifact(t, artifactPath).Findings,
		"the artifact holds every finding")
	published := terminal.publication()
	var findings []string
	for _, finding := range published.Findings {
		findings = append(findings, finding.ID)
	}
	assert.Equal(t, []string{string(open.ID)}, findings, "a closed finding is never published as an open one")
	at := surfacev1.Revision(earlier)
	start, end := 2, 3
	assert.Equal(t, []surfacev1.ClosedFinding{{ID: string(fixed.ID),
		Anchor:  surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: &fixed.Anchor.Path, StartLine: &start, EndLine: &end},
		Problem: fixed.Substance.Problem, Cause: surfacev1.ClosedFindingCauseFixed, At: &at}}, published.Closed)
}

func TestPrevious_AnIssueFoundAgainAfterItsFixIsLinkedToTheEarlierFinding(t *testing.T) {
	var fixed review.Finding
	fixture, _, previousPath := reviewedThenMoved(t, func(earlier string) []review.Finding {
		fixed = unrounded(earlier[:7]+"-p1-correctness-9", review.SeverityBlocking)
		fixed.Closure = &review.Closure{Cause: review.ClosureFixed, At: review.Revision(earlier)}
		return []review.Finding{fixed}
	})
	m := raisesAgain(t, fixed.ID)

	artifact, published := reviewLarge(t, fixture, m, "--previous", previousPath)

	assert.Contains(t, openingOf(m.Requests(integration_test.SynthesizerTask)[0]), `<material kind="closed_finding">`+"\n"+string(fixed.ID)+" (correctness, blocking)\n")
	require.Len(t, artifact.Findings, 2)
	assert.Equal(t, fixed, artifact.Findings[0])
	assert.Equal(t, fixed.ID, artifact.Findings[1].RecursOf)
	assert.Equal(t, review.OutcomeBlocked, artifact.Verdict.Outcome)
	require.Len(t, published.Findings, 1)
	assert.Equal(t, string(fixed.ID), *published.Findings[0].RecursOf)
	assert.Len(t, published.Closed, 1)
}

func TestPrevious_AnIssueFoundAgainStaysClosedOnlyWhileItsCodeIsUnchanged(t *testing.T) {
	const reworked = "def total(price, quantity):\n    amount = quantity * price\n    return amount\n"
	for name, tc := range map[string]struct {
		cause  review.ClosureCause
		path   string
		pushed string
		stands bool
	}{
		"withdrawn, and other code changed":            {review.ClosureWithdrawn, "NOTES.md", "Callers round.\n", false},
		"accepted, and other code changed":             {review.ClosureAccepted, "NOTES.md", "Callers round.\n", false},
		"resolved by a person, and other code changed": {review.ClosureResolvedByPerson, "NOTES.md", "Callers round.\n", false},
		"withdrawn, and its code changed":              {review.ClosureWithdrawn, "app/orders.py", reworked, true},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := featureBranch(t)
			closed, path := blockedAt(t, fixture, review.LensCorrectness)
			previous := writtenArtifact(t, path)
			// The new finding's id ends as this one's did.
			closed.ID = closed.ID[:7] + "-p1-correctness-9"
			closed.Closure = &review.Closure{Cause: tc.cause, By: "jo", Concurs: tc.cause == review.ClosureAccepted, At: previous.Change.Standing.Head}
			previous.Findings = []review.Finding{closed}
			encoded, err := json.Marshal(previous)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(path, encoded, 0o600))
			fixture.Write(tc.path, tc.pushed)
			fixture.Commit("Move on")

			artifact, published := reviewLarge(t, fixture, raisesAgain(t, closed.ID), "--previous", path)

			if tc.stands {
				assert.Equal(t, review.OutcomeBlocked, artifact.Verdict.Outcome)
				require.Len(t, artifact.Findings, 2)
				assert.Equal(t, closed, artifact.Findings[0])
				assert.Equal(t, closed.ID, artifact.Findings[1].RecursOf)
				assert.Equal(t, "The amount is not rounded.", published.Summary)
				return
			}
			assert.Equal(t, review.OutcomeApprovableClean, artifact.Verdict.Outcome)
			require.Len(t, artifact.Findings, 1)
			assert.Len(t, artifact.Findings[0].MergedFrom, 2)
			assert.Empty(t, published.Findings)
			assert.Equal(t, "No finding is open.", published.Summary)
			require.Len(t, published.Closed, 1)
			assert.Equal(t, surfacev1.Revision(artifact.Change.Standing.Head), *published.Closed[0].FoundAgain)
		})
	}
}

// A review whose correctness lens finds the issue of the closed finding given.
func raisesAgain(t *testing.T, closed review.FindingID) *integration_test.Model {
	return integration_test.NewModel(t, integration_test.Script{
		Lens: func(lens review.Lens, _ review.PartitionID, turn integration_test.Turn) inference.Response {
			switch {
			case lens != review.LensCorrectness:
				return integration_test.Call("finish", `{}`)
			case turn.Number == 1:
				return integration_test.Call("read_file", `{"path":"app/orders.py"}`)
			}
			return found("blocking", "app/orders.py", 1, 3)
		},
		Synthesizer: func(turn integration_test.Turn) inference.Response {
			if turn.Request.Messages[0].Content[0].Text != integration_test.SynthesizerTask {
				return integration_test.Call("submit_review", `{"summary":"No finding is open."}`)
			}
			return integration_test.Call("submit_review", `{"raised_again":[{"finding":"`+minted(turn, "p1-correctness-1")+`","closed":"`+string(closed)+`"}],`+
				`"summary":"The amount is not rounded."}`)
		},
	})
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
	assert.Equal(t, []review.Finding{stillHolding(open, fixture.Git("rev-parse", "HEAD"))}, artifact.Findings)
	assert.Equal(t, review.OutcomeBlocked, artifact.Verdict.Outcome)
	assert.Len(t, m.Requests(integration_test.SynthesizerTask), 1, "an earlier open finding alone is still summarized")
	assert.Len(t, terminal.publication().Findings, 1)
}

// An author's word alone never clears the way to approval: an earlier
// blocking finding carried as accepted without Panel concurring blocks no
// longer, and the rules hand the change to a person. It is not re-checked.
func TestPrevious_ABlockerAcceptedWithoutConcurrenceNeedsAPerson(t *testing.T) {
	var accepted review.Finding
	fixture, earlier, previousPath := reviewedThenMoved(t, func(earlier string) []review.Finding {
		accepted = unrounded(earlier[:7]+"-p1-correctness-1", review.SeverityBlocking)
		accepted.Closure = &review.Closure{Cause: review.ClosureAccepted, By: "the author", At: review.Revision(earlier)}
		return []review.Finding{accepted}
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
	assert.Equal(t, review.OutcomeNeedsPerson, artifact.Verdict.Outcome)
	assert.Equal(t, []review.Finding{accepted}, artifact.Findings)
	assert.Empty(t, m.Requests(integration_test.RecheckTask(review.LensCorrectness)))
	published := terminal.publication()
	category, about := "accepted_without_concurrence", string(accepted.ID)
	assert.Contains(t, published.Risks, surfacev1.Risk{Source: surfacev1.RiskSourceRules, Category: &category, Finding: &about,
		Reason: "the blocking finding on app/orders.py:2–3 was accepted by the author, and Panel does not agree it is harmless, so a person approves the change"})
	require.Len(t, published.Closed, 1)
	assert.Equal(t, surfacev1.Revision(earlier), *published.Closed[0].At, "a later review keeps the head it was accepted at")
	assert.False(t, *published.Closed[0].Concurs)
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

// The feature branch with its own REVIEW.md, reviewed once at that head with
// correctness raising the unrounded amount; the first review's artifact is
// written to the path returned.
func reviewedOnce(t *testing.T) (*integration_test.Repository, string) {
	t.Helper()
	fixture := featureBranch(t)
	fixture.Write("REVIEW.md", "Check that totals are rounded.\n")
	fixture.Commit("Ask reviews to check rounding")
	m := integration_test.NewModel(t, integration_test.Script{
		Lens: func(lens review.Lens, _ review.PartitionID, _ integration_test.Turn) inference.Response {
			if lens == review.LensCorrectness {
				return found("advisory", "app/orders.py", 1, 3)
			}
			return integration_test.Call("finish", `{}`)
		},
	})
	t.Chdir(fixture.Dir)
	path := filepath.Join(t.TempDir(), "first.json")
	reviewAgain(t, m, "--artifact", path)
	return fixture, path
}

func reviewAgain(t *testing.T, m *integration_test.Model, args ...string) {
	t.Helper()
	settingsPath, _ := operatorSettings(t)
	launcher, _ := publishedTo(t)
	var stderr bytes.Buffer
	code := cli.RunWith("v1", append([]string{"review", "--settings", settingsPath}, args...), &bytes.Buffer{}, &stderr, wired(m.Provider, launcher))
	require.Equal(t, 0, code, stderr.String())
}

func pathsOf(hunks []review.Hunk) []string {
	var paths []string
	for _, hunk := range hunks {
		if !slices.Contains(paths, hunk.Path) {
			paths = append(paths, hunk.Path)
		}
	}
	slices.Sort(paths)
	return paths
}

func openingOf(request inference.Request) string {
	var text strings.Builder
	for _, segment := range request.Opening {
		text.WriteString(segment.Text)
	}
	return text.String()
}

// A re-review examines anew only what changed since the last complete
// review: the new commit's hunk alone is planned and examined, every other
// hunk is recorded as examined at the earlier head, the earlier finding is
// still carried, and the rules' risk flags are worked out over the whole
// change.
func TestPrevious_ASecondReviewExaminesOnlyWhatChangedSinceTheFirst(t *testing.T) {
	fixture, firstPath := reviewedOnce(t)
	first := writtenArtifact(t, firstPath)
	require.Equal(t, review.OutcomeNeedsPerson, first.Verdict.Outcome, "the change edits REVIEW.md")
	require.Len(t, first.Findings, 1)
	fixture.Write("app/orders.py", "def total(price, quantity):\n    amount = price * quantity\n    return amount  # named\n")
	fixture.Commit("Say the amount is named")
	m := integration_test.NewModel(t, integration_test.Script{})
	secondPath := filepath.Join(t.TempDir(), "second.json")

	reviewAgain(t, m, "--previous", firstPath, "--artifact", secondPath)

	second := writtenArtifact(t, secondPath)
	plan := second.Plan
	assert.Equal(t, review.ScopeDelta, plan.Scope)
	assert.Equal(t, first.Change.Standing.Head, plan.Since)
	assert.Equal(t, "the last complete review, at "+string(first.Change.Standing.Head[:12])+", examined what is unchanged since", plan.ScopeReason)
	require.Len(t, plan.Partitions, 1)
	assert.Equal(t, []string{"app/orders.py"}, pathsOf(plan.Partitions[0].Hunks), "only the new commit's hunk is examined anew")
	assert.Equal(t, []string{"REVIEW.md", "gen/x_pb2.py", "proto/x.proto", "tests/test_orders.py"}, pathsOf(plan.ExaminedEarlier),
		"every other hunk is accounted for as examined at the earlier head")
	assert.Equal(t, []review.Finding{stillHolding(first.Findings[0], fixture.Git("rev-parse", "HEAD"))}, second.Findings, "the earlier finding is carried")
	assert.True(t, slices.ContainsFunc(second.Risks, func(r review.RiskFlag) bool { return r.Category == "repository_rules_changed" }),
		"a risk flag is the whole change's, whatever the scope")
	assert.Equal(t, review.OutcomeNeedsPerson, second.Verdict.Outcome)
	assert.Empty(t, second.Coverage.Shortfalls)

	scout := m.ScoutRequests()
	require.NotEmpty(t, scout)
	assert.Contains(t, scout[0].Messages[0].Content[0].Text, opening.UnchangedLine+"h1, h3, h4, h5.",
		"every block but app/orders.py's, numbered by path, is named unchanged")
	assert.Contains(t, openingOf(scout[0]), "+message Y", "the Scout is shown the whole change")
	lens := m.Requests(integration_test.LensTask(review.LensCorrectness, "p1"))
	require.NotEmpty(t, lens)
	shown := openingOf(lens[0])
	assert.Contains(t, shown, "+    return amount  # named")
	assert.NotContains(t, shown, "+message Y", "a lens is shown only what it examines anew")
	assert.Contains(t, shown, `<material kind="earlier_finding">`+"\n"+string(first.Findings[0].ID))
}

// Nothing is silently lost: an earlier review that fell short examined too
// little to stand for any part of the next one, whether or not the change has
// moved since; the earlier findings are still carried.
func TestPrevious_ASecondReviewWidensToTheWholeChange(t *testing.T) {
	for name, moved := range map[string]bool{"after an incomplete review": true, "after an incomplete review of the same head": false} {
		t.Run(name, func(t *testing.T) {
			fixture, firstPath := reviewedOnce(t)
			first := writtenArtifact(t, firstPath)
			first.Verdict = review.Verdict{Outcome: review.OutcomeIncomplete, Holds: []review.Outcome{review.OutcomeIncomplete}}
			first.Coverage.Shortfalls = []review.Shortfall{{Partition: "p1", Lens: review.LensTests, Reason: "its budget ran out"}}
			encoded, err := json.Marshal(first)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(firstPath, encoded, 0o600))
			if moved {
				fixture.Write("app/orders.py", "def total(price, quantity):\n    amount = price * quantity\n    return amount  # named\n")
				fixture.Commit("Say the amount is named")
			}
			m := integration_test.NewModel(t, integration_test.Script{})
			secondPath := filepath.Join(t.TempDir(), "second.json")

			reviewAgain(t, m, "--previous", firstPath, "--artifact", secondPath)

			second := writtenArtifact(t, secondPath)
			assert.Equal(t, review.ScopeWhole, second.Plan.Scope)
			assert.Equal(t, "the earlier review was not complete", second.Plan.ScopeReason)
			assert.Empty(t, second.Plan.Since)
			assert.Empty(t, second.Plan.ExaminedEarlier)
			require.Len(t, second.Plan.Partitions, 1)
			assert.Equal(t, []string{"REVIEW.md", "app/orders.py", "gen/x_pb2.py", "proto/x.proto", "tests/test_orders.py"}, pathsOf(second.Plan.Partitions[0].Hunks))
			assert.Equal(t, []review.Finding{stillHolding(first.Findings[0], fixture.Git("rev-parse", "HEAD"))}, second.Findings, "the earlier finding is carried")
			scout := m.ScoutRequests()
			require.NotEmpty(t, scout)
			assert.NotContains(t, scout[0].Messages[0].Content[0].Text, opening.UnchangedLine)
		})
	}
}

// The Scout may widen a narrowed review when the rest of the change alters
// what it sets out to do: the whole change is then placed and examined, and
// the Scout's reason is the scope's.
func TestPrevious_TheScoutWidensASecondReviewToTheWholeChange(t *testing.T) {
	fixture, firstPath := reviewedOnce(t)
	first := writtenArtifact(t, firstPath)
	fixture.Write("app/orders.py", "def total(price, quantity):\n    amount = price * quantity\n    return amount  # named\n")
	fixture.Commit("Say the amount is named")
	const reason = "The new commit makes the amount the schema's own."
	m := integration_test.NewModel(t, integration_test.Script{Widen: reason})
	secondPath := filepath.Join(t.TempDir(), "second.json")

	reviewAgain(t, m, "--previous", firstPath, "--artifact", secondPath)

	second := writtenArtifact(t, secondPath)
	plan := second.Plan
	assert.Equal(t, review.ScopeWhole, plan.Scope)
	assert.Equal(t, reason, plan.ScopeReason)
	assert.Empty(t, plan.Since)
	assert.Empty(t, plan.ExaminedEarlier)
	require.Len(t, plan.Partitions, 1)
	assert.Equal(t, []string{"REVIEW.md", "app/orders.py", "gen/x_pb2.py", "proto/x.proto", "tests/test_orders.py"}, pathsOf(plan.Partitions[0].Hunks),
		"every block is placed, the unchanged ones included")
	assert.Equal(t, []review.Finding{stillHolding(first.Findings[0], fixture.Git("rev-parse", "HEAD"))}, second.Findings, "the earlier finding is carried")
	assert.Empty(t, second.Coverage.Shortfalls)
	scout := m.ScoutRequests()
	require.NotEmpty(t, scout)
	assert.Contains(t, scout[0].Messages[0].Content[0].Text, opening.UnchangedLine, "the plan the Scout widened was narrowed")
}

// A re-review raises a new risk only from what changed: the first review's
// risk stands while its lines do, a review that starts over included, and is
// judged again once they change.
func TestPrevious_ASecondReviewRaisesRisksOnlyFromWhatChanged(t *testing.T) {
	risk := func(does, path string, start, end int) integration_test.Risk {
		return integration_test.Risk{Does: does, Kind: "allows", Citations: []review.CodeRef{{Path: path, StartLine: start, EndLine: end}}}
	}
	recorded := func(r integration_test.Risk) review.RiskFlag {
		return review.RiskFlag{Source: review.RiskFromScout, Reason: r.Does, Citations: r.Citations}
	}
	const (
		standing = "These risks from the last review still stand; raise none of them again:"
		again    = "The code of these risks from the last review may have changed since; report each again only if the change still does it, with its id in earlier:"
	)
	onOldCode := risk("Adds a message others store.", "proto/x.proto", 2, 2)
	first := risk("Names the amount for every caller.", "app/orders.py", 2, 2)
	first.Citations = append(first.Citations, onOldCode.Citations...)
	shifted := risk(first.Does, "app/orders.py", 3, 3)
	shifted.Citations = append(shifted.Citations, onOldCode.Citations...)
	pushTo := func(path, content string) func(*integration_test.Repository) {
		return func(fixture *integration_test.Repository) {
			fixture.Write(path, content)
			fixture.Commit("Move on")
		}
	}
	elsewhere := pushTo("tests/test_orders.py", "def test_total():\n    assert total(2, 4) == 8\n")
	toItsLines := pushTo("app/orders.py", "def total(price, quantity):\n    amount = quantity * price\n    return amount\n")
	rewritten := risk("Names the amount for every caller, still.", "app/orders.py", 2, 2)
	reworded := risk("Callers see the amount's name.", "tests/test_orders.py", 2, 2)
	for name, tc := range map[string]struct {
		move    func(*integration_test.Repository)
		raised  []integration_test.Risk
		want    []review.RiskFlag
		told    string
		notTold []string
		outcome review.Outcome
	}{
		"a push elsewhere":                          {elsewhere, []integration_test.Risk{onOldCode}, []review.RiskFlag{recorded(first)}, standing, []string{again}, review.OutcomeNeedsPerson},
		"a push elsewhere, raised again from there": {elsewhere, []integration_test.Risk{reworded}, []review.RiskFlag{recorded(first), recorded(reworded)}, standing, []string{again}, review.OutcomeNeedsPerson},
		"a push above its lines": {pushTo("app/orders.py", "# Orders.\ndef total(price, quantity):\n    amount = price * quantity\n    return amount\n"),
			nil, []review.RiskFlag{recorded(shifted)}, standing, []string{again}, review.OutcomeNeedsPerson},
		"a push to its lines, raised again":                       {toItsLines, []integration_test.Risk{rewritten}, []review.RiskFlag{recorded(rewritten)}, again, []string{standing}, review.OutcomeNeedsPerson},
		"a push to some of its lines, raised again from the rest": {toItsLines, []integration_test.Risk{onOldCode}, []review.RiskFlag{recorded(onOldCode)}, again, []string{standing}, review.OutcomeNeedsPerson},
		"a push to its lines, not raised again":                   {toItsLines, nil, nil, again, []string{standing}, review.OutcomeApprovableClean},
		"a rebase": {func(fixture *integration_test.Repository) {
			fixture.Git("checkout", "--quiet", "main")
			fixture.Write("AGENTS.md", "Keep pricing in app/, always.\n")
			fixture.Commit("Move main on")
			fixture.Git("checkout", "--quiet", "feature")
			fixture.Git("rebase", "--quiet", "main")
		}, []integration_test.Risk{onOldCode}, []review.RiskFlag{recorded(first)}, standing, []string{again}, review.OutcomeNeedsPerson},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := featureBranch(t)
			t.Chdir(fixture.Dir)
			firstPath, secondPath := filepath.Join(t.TempDir(), "first.json"), filepath.Join(t.TempDir(), "second.json")
			reviewAgain(t, integration_test.NewModel(t, integration_test.Script{Risks: []integration_test.Risk{first}}), "--artifact", firstPath)
			firstRisks := writtenArtifact(t, firstPath).Risks
			require.Equal(t, []review.RiskFlag{recorded(first)}, withoutIDsOrHeads(t, firstRisks))
			tc.move(fixture)
			m := integration_test.NewModel(t, integration_test.Script{Risks: tc.raised})

			reviewAgain(t, m, "--previous", firstPath, "--artifact", secondPath)

			second := writtenArtifact(t, secondPath)
			assert.Equal(t, tc.want, withoutIDsOrHeads(t, second.Risks))
			if tc.told == standing {
				assert.Equal(t, firstRisks[0].ID, second.Risks[0].ID, "a risk that stands is found again on its thread")
			}
			assert.Equal(t, tc.outcome, second.Verdict.Outcome)
			task := m.ScoutRequests()[0].Messages[0].Content[0].Text
			assert.Contains(t, task, tc.told)
			for _, line := range tc.notTold {
				assert.NotContains(t, task, line)
			}
		})
	}
}

// The rebase brings in a file the change does not touch, and the push that
// follows it changes one the change does.
func TestPrevious_AfterARebaseSpecialistsAreToldWhatChangedAndWhereItCameFrom(t *testing.T) {
	fixture := featureBranch(t)
	t.Chdir(fixture.Dir)
	firstPath, secondPath := filepath.Join(t.TempDir(), "first.json"), filepath.Join(t.TempDir(), "second.json")
	first := integration_test.NewModel(t, integration_test.Script{})
	reviewAgain(t, first, "--artifact", firstPath)
	fixture.Git("checkout", "--quiet", "main")
	fixture.Write("app/tax.py", "RATE = 0.2\n")
	fixture.Commit("Add the tax rate")
	fixture.Git("checkout", "--quiet", "feature")
	fixture.Git("rebase", "--quiet", "main")
	fixture.Write("tests/test_orders.py", "def test_total():\n    assert total(2, 4) == 8\n")
	fixture.Commit("Test another total")
	second := integration_test.NewModel(t, integration_test.Script{})

	reviewAgain(t, second, "--previous", firstPath, "--artifact", secondPath)

	const told = "An earlier review examined this change. Since then:\n" +
		"Files of the change that differ: \"tests/test_orders.py\"\n" +
		"Files the target changed, now under this change: \"app/tax.py\"\n"
	opened := func(m *integration_test.Model) string {
		return m.Requests(integration_test.LensTask(review.LensCorrectness, "p1"))[0].Opening[0].Text
	}
	assert.NotContains(t, opened(first), "An earlier review examined this change.")
	assert.Contains(t, opened(second), told)
	assert.Equal(t, review.ScopeWhole, writtenArtifact(t, secondPath).Plan.Scope)
}

// Git follows an open finding's lines, so after lines are added above them the
// next review shows, keeps and publishes the finding where its code now is.
func TestPrevious_AFindingFollowsItsLinesWhenLinesAreAddedAbove(t *testing.T) {
	fixture := featureBranch(t)
	blocker, firstPath := blockedAt(t, fixture, review.LensCorrectness)
	require.Equal(t, review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 2, EndLine: 3}, blocker.Anchor)
	fixture.Write("app/orders.py", "import decimal\n\ndef total(price, quantity):\n    amount = price * quantity\n    return amount\n")
	fixture.Commit("Import decimal")
	m := integration_test.NewModel(t, integration_test.Script{Recheck: func(_ review.Lens, turn integration_test.Turn) inference.Response {
		return integration_test.Rechecked(turn, nil)
	}})

	second, published := reviewLarge(t, fixture, m, "--previous", firstPath)

	require.Len(t, second.Findings, 1)
	followed := second.Findings[0]
	assert.Equal(t, review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 4, EndLine: 5}, followed.Anchor)
	assert.Equal(t, second.Change.Standing.Head, followed.PlacedAt)
	assert.Equal(t, blocker.RaisedAt, followed.RaisedAt, "it was still raised at the earlier head")
	assert.Equal(t, blocker.Citations, followed.Citations, "its evidence stays at the head it was raised at")
	assert.Contains(t, m.Requests(integration_test.RecheckTask(review.LensCorrectness))[0].Opening[1].Text, "At: app/orders.py, lines 4–5")
	require.Len(t, published.Findings, 1)
	anchor := published.Findings[0].Anchor
	assert.Equal(t, []int{4, 5}, []int{*anchor.StartLine, *anchor.EndLine})
	assert.Equal(t, surfacev1.Revision(followed.PlacedAt), *published.Findings[0].PlacedAt, "an adapter links it at the head reviewed")
}

// Git follows an open finding's block to another file, and only the review
// that saw the move publishes where the finding was before it.
func TestPrevious_AFindingWhoseBlockMovedToAnotherFileIsPublishedWithWhereItWas(t *testing.T) {
	fixture := featureBranch(t)
	blocker, firstPath := blockedAt(t, fixture, review.LensCorrectness)
	fixture.Write("app/orders.py", "from app.tax import total\n")
	fixture.Write("app/tax.py", "\"\"\"Tax.\"\"\"\n\ndef total(price, quantity):\n    amount = price * quantity\n    return amount\n")
	fixture.Commit("Move the amount to tax")
	m := integration_test.NewModel(t, integration_test.Script{Recheck: func(_ review.Lens, turn integration_test.Turn) inference.Response {
		return integration_test.Rechecked(turn, nil)
	}})

	second, published := reviewLarge(t, fixture, m, "--previous", firstPath)

	require.Len(t, second.Findings, 1)
	assert.Equal(t, review.Anchor{Kind: review.AnchorLines, Path: "app/tax.py", StartLine: 4, EndLine: 5}, second.Findings[0].Anchor)
	assert.Equal(t, &blocker.Anchor, second.Findings[0].MovedFrom)
	require.Len(t, published.Findings, 1)
	require.NotNil(t, published.Findings[0].MovedFrom, "the adapter is told, so it can reply on the finding's thread")
	assert.Equal(t, "app/orders.py", *published.Findings[0].MovedFrom.Path)
	assert.Equal(t, "app/tax.py", *published.Findings[0].Anchor.Path)
}

func TestPrevious_ARiskWhoseLinesChangedIsTheSameWhenRaisedAgainAndClosesOtherwise(t *testing.T) {
	named := integration_test.Risk{Does: "Names the amount for every caller.", Kind: "allows", Citations: []review.CodeRef{{Path: "app/orders.py", StartLine: 2, EndLine: 2}}}
	for name, raised := range map[string]bool{"raised again": true, "not raised again": false} {
		t.Run(name, func(t *testing.T) {
			fixture := featureBranch(t)
			t.Chdir(fixture.Dir)
			firstPath, secondPath := filepath.Join(t.TempDir(), "first.json"), filepath.Join(t.TempDir(), "second.json")
			reviewAgain(t, integration_test.NewModel(t, integration_test.Script{Risks: []integration_test.Risk{named}}), "--artifact", firstPath)
			first := writtenArtifact(t, firstPath).Risks
			require.Len(t, first, 1)
			fixture.Write("app/orders.py", "def total(price, quantity):\n    amount = quantity * price\n    return amount\n")
			fixture.Commit("Swap the factors")
			script, still := integration_test.Script{}, named
			if raised {
				still.Does, still.Earlier = "Names the amount for every caller, still.", first[0].ID
				script.Risks = []integration_test.Risk{still}
			}

			reviewAgain(t, integration_test.NewModel(t, script), "--previous", firstPath, "--artifact", secondPath)

			second := writtenArtifact(t, secondPath)
			if raised {
				want := first[0]
				want.Reason, want.RaisedAt = still.Does, second.Change.Standing.Head
				assert.Equal(t, []review.RiskFlag{want}, second.Risks)
				assert.Empty(t, second.ClosedRisks)
				return
			}
			assert.Empty(t, second.Risks)
			assert.Equal(t, []review.ClosedRisk{{Risk: first[0], Cause: review.RiskNoLongerStands, At: second.Change.Standing.Head}}, second.ClosedRisks)
			assert.Equal(t, review.OutcomeApprovableClean, second.Verdict.Outcome)
		})
	}
}
