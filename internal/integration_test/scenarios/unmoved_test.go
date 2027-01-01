package scenarios

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/review"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const notMoved = "The change has not moved since the last review, so none of it was examined afresh. "

// The second review runs no model, so its mock is asked nothing; the third,
// after a push, narrows from the second's record.
func TestUnmoved_WithNothingOpenNoModelRunsAndALaterPushNarrowsFromThatRecord(t *testing.T) {
	fixture := featureBranch(t)
	t.Chdir(fixture.Dir)
	dir := t.TempDir()
	firstPath, secondPath, thirdPath := filepath.Join(dir, "first.json"), filepath.Join(dir, "second.json"), filepath.Join(dir, "third.json")
	risk := integration_test.Risk{Does: "Adds a message others store.", Kind: "allows", Citations: []review.CodeRef{{Path: "proto/x.proto", StartLine: 2, EndLine: 2}}}
	reviewAgain(t, integration_test.NewModel(t, integration_test.Script{Risks: []integration_test.Risk{risk}}), "--artifact", firstPath)
	first := writtenArtifact(t, firstPath)
	require.Equal(t, review.OutcomeNeedsPerson, first.Verdict.Outcome)

	reviewAgain(t, &integration_test.Model{Provider: inference.NewMockProvider(t)}, "--previous", firstPath, "--artifact", secondPath)

	second := writtenArtifact(t, secondPath)
	assert.Empty(t, second.Usage)
	assert.Equal(t, first.Verdict, second.Verdict)
	assert.Equal(t, first.Risks, second.Risks, "the Scout's risk is carried")
	assert.Equal(t, notMoved+"No finding was open to re-check. Comments on the change itself are not read.", second.Summary)
	assert.Equal(t, review.Plan{Intent: first.Plan.Intent, Scope: review.ScopeDelta, ScopeReason: "the change has not moved since the last complete review",
		Since: first.Change.Standing.Head, ExaminedEarlier: first.Plan.Partitions[0].Hunks}, second.Plan)
	assert.Empty(t, second.Coverage.Shortfalls)

	fixture.Write("app/orders.py", "def total(price, quantity):\n    amount = price * quantity\n    return amount  # named\n")
	fixture.Commit("Say the amount is named")
	m := integration_test.NewModel(t, integration_test.Script{})

	reviewAgain(t, m, "--previous", secondPath, "--artifact", thirdPath)

	third := writtenArtifact(t, thirdPath)
	assert.Equal(t, review.ScopeDelta, third.Plan.Scope)
	assert.Equal(t, second.Change.Standing.Head, third.Plan.Since)
	require.Len(t, third.Plan.Partitions, 1)
	assert.Equal(t, []string{"app/orders.py"}, pathsOf(third.Plan.Partitions[0].Hunks))
	assert.Equal(t, []string{"gen/x_pb2.py", "proto/x.proto", "tests/test_orders.py"}, pathsOf(third.Plan.ExaminedEarlier))
	assert.Equal(t, first.Risks, third.Risks)
	assert.NotContains(t, third.Summary, notMoved)
}

// A blocker and an advisory are open. Only one with something new to weigh is
// re-checked, by its own lens, and the verdict follows.
func TestUnmoved_OnlyOpenFindingsWithSomethingNewAreReChecked(t *testing.T) {
	const plainly = "Totals must read plainly."
	const same, edited = "Name the amount\\n\\nSo the total reads plainly.", "Name the amount, rounded by the caller."
	const nothingNew = "No open finding was re-checked (0 of 2): the description and linked issues are the same, there is no new comment to weigh, and none has a reply for Panel to weigh."
	comment := func(role string) string {
		return `{"id":"4","author":"jo","role":"` + role + `","body":"The caller rounds.","at":"2100-01-01T00:00:00Z"},`
	}
	reply := func(role string) string {
		return `,"replies":[{"by":"jo","role":"` + role + `","body":"The caller rounds."}]`
	}
	for name, tc := range map[string]struct {
		description, issue, replies, comment, answers string
		withdrawn                                     []review.Lens
		rechecked                                     []review.Lens
		outcome                                       review.Outcome
		told                                          string
	}{
		"only /panel": {same, plainly, "", "", "", nil, nil, review.OutcomeBlocked,
			nothingNew},
		"a stranger's reply": {same, plainly, reply("other"), "", "", nil, nil, review.OutcomeBlocked,
			nothingNew},
		"a right reply on one": {same, plainly, reply("writer"), "", "", []review.Lens{review.LensCorrectness}, []review.Lens{review.LensCorrectness}, review.OutcomeApprovableWithAdvisories,
			"Open findings with a reply were sent to a re-check: 1 of 2."},
		"the description edited": {edited, plainly, reply("writer"), "", "", []review.Lens{review.LensCorrectness}, []review.Lens{review.LensCorrectness, review.LensTests}, review.OutcomeApprovableWithAdvisories,
			"Since then its description changed, so open findings were sent to a re-check: 2 of 2."},
		"a linked issue edited": {same, "Totals must be rounded.", "", "", "", nil, []review.Lens{review.LensCorrectness, review.LensTests}, review.OutcomeBlocked,
			"Since then its linked issues changed, so open findings were sent to a re-check: 2 of 2."},
		"a comment on the change": {same, plainly, "", comment("writer"), "", []review.Lens{review.LensCorrectness}, []review.Lens{review.LensCorrectness, review.LensTests}, review.OutcomeApprovableWithAdvisories,
			"Since then it has new comments, so open findings were sent to a re-check: 2 of 2. Comments on the change put to a re-check: 1 of 1."},
		"a stranger's comment": {same, plainly, "", comment("other"), "", nil, nil, review.OutcomeBlocked,
			nothingNew + " New comments left out, their writers being neither the change's author nor able to write to the repository: 1."},
		"a question answered long before": {same, plainly, "", "", `{"to":"1","text":"The caller rounds it.","at":"2020-01-01T00:01:00Z"}`, []review.Lens{review.LensCorrectness}, []review.Lens{review.LensCorrectness, review.LensTests}, review.OutcomeApprovableWithAdvisories,
			"Panel answered questions on the change, so open findings were sent to a re-check: 2 of 2. Comments on the change put to a re-check: 1 of 1."},
	} {
		t.Run(name, func(t *testing.T) {
			fixture, _, record, first := raisedOnHost(t, func(lens review.Lens) inference.Response {
				switch lens {
				case review.LensCorrectness:
					return found("blocking", "app/orders.py", 1, 3)
				case review.LensTests:
					return found("advisory", "app/orders.py", 1, 3)
				}
				return integration_test.Call("finish", `{}`)
			})
			require.Len(t, first.Findings, 2)
			replied := first.Findings[slices.IndexFunc(first.Findings, func(f review.Finding) bool { return f.Lens == review.LensCorrectness })]
			change := changeOn(fixture)
			h := hostAnswering(t, map[string]answer{
				surfacev1.MethodInitialize: result(`{"version":"1.0-draft","capabilities":{"reads":{"issues":true,"discussion":true},"record":true,"threads":{"lines":true,"replies":true},"previous_review":true,"conversation":true}}`),
				surfacev1.MethodReadChange: result(`{"change":` + change + `,"description":"` + tc.description + `","issues":[{"reference":"#12","title":"Totals","body":"` + tc.issue + `"}],"discussion":[` + tc.comment +
					`{"id":"1","author":"jo","role":"writer","body":"Long before.","at":"2020-01-01T00:00:00Z"},` +
					`{"id":"2","author":"jo","role":"writer","body":"/panel","at":"2100-01-01T00:00:00Z"},` +
					`{"id":"3","author":"jo","role":"writer","body":"On a line.","at":"2100-01-01T00:00:00Z","thread":"T9","anchor":{"kind":"file","path":"app/orders.py"}}],"answers":[` + tc.answers + `]}`),
				surfacev1.MethodReadRecord:   kept(record),
				surfacev1.MethodReadPrevious: result(`{"threads":[{"thread":"T1","finding":"` + string(replied.ID) + `"` + tc.replies + `}]}`),
				surfacev1.MethodStillStands:  stands(change),
				surfacev1.MethodPublish:      result(`{"threads":[]}`),
			})
			m := integration_test.NewModel(t, integration_test.Script{Recheck: func(lens review.Lens, turn integration_test.Turn) inference.Response {
				if !slices.Contains(tc.withdrawn, lens) {
					return integration_test.Rechecked(turn, nil)
				}
				switch turn.Number {
				case 1:
					return integration_test.Call("read_file", `{"path":"app/orders.py"}`)
				case 2:
					return integration_test.Call("recheck_finding", `{"id":"`+string(replied.ID)+`","result":"withdrawn","reason":"The caller rounds.",`+
						`"citations":[{"path":"app/orders.py","start_line":2,"end_line":3}]}`)
				}
				return integration_test.Call("finish", `{}`)
			}})
			artifactPath := filepath.Join(t.TempDir(), "second.json")

			code, _, stderr := reviewOnHost(t, hostSettings(t, ""), m.Provider, h, "--artifact", artifactPath)

			require.Equal(t, 0, code, stderr)
			second := writtenArtifact(t, artifactPath)
			assert.Empty(t, m.ScoutRequests())
			assert.Empty(t, second.Plan.Partitions)
			assert.Equal(t, tc.outcome, second.Verdict.Outcome)
			var rechecked []review.Lens
			for _, used := range second.Usage {
				if used.Persona == "specialist" {
					rechecked = append(rechecked, used.Lens)
				}
			}
			assert.Equal(t, tc.rechecked, rechecked)
			for i, finding := range second.Findings {
				if closed := finding.ID == replied.ID && tc.withdrawn != nil; closed {
					assert.Equal(t, review.ClosureWithdrawn, finding.Closure.Cause)
				} else if !slices.Contains(tc.rechecked, finding.Lens) {
					assert.Equal(t, first.Findings[i], finding, "it stays open as it was")
				}
			}
			for _, lens := range tc.rechecked {
				opening := m.Requests(integration_test.RecheckTask(lens))[0].Opening
				said := `<material kind="comment">` + "\nOn the change, from jo, someone who can write to the repository:\nThe caller rounds.\n</material>"
				assert.Equal(t, tc.comment != "", slices.Contains(opening, inference.Segment{Text: said, Shared: true}), "every lens is given the comment, alone")
			}
			published := h.sent("publish")[0]["review"].(map[string]any)
			if tc.withdrawn != nil {
				closed := published["closed"].([]any)[0].(map[string]any)
				assert.Equal(t, []any{string(replied.ID), "withdrawn", "The caller rounds."}, []any{closed["id"], closed["cause"], closed["reason"]}, "answered on its thread")
			}
			summary, told := published["summary"], notMoved+tc.told
			if len(tc.rechecked) == 0 {
				assert.Empty(t, second.Usage, "not even the Synthesizer runs")
				assert.Equal(t, told, summary)
			} else {
				assert.Equal(t, told+" Nothing to merge.", summary, "the Synthesizer's summary follows")
			}
		})
	}
}

// On a change that moved, a comment reaches the re-checks and nobody else.
func TestRecheck_AfterAPushOnlyReChecksAreGivenACommentOnTheChange(t *testing.T) {
	settingsPath, record, change, first := recordedThenMoved(t)
	h := hostAnswering(t, map[string]answer{
		surfacev1.MethodInitialize: result(`{"version":"1.0-draft","capabilities":{"reads":{"discussion":true},"record":true}}`),
		surfacev1.MethodReadChange: result(`{"change":` + change + `,"description":"Name the amount","discussion":[` +
			`{"id":"4","author":"ann","role":"author","body":"The caller rounds.","at":"2100-01-01T00:00:00Z"}]}`),
		surfacev1.MethodReadRecord:  kept(record),
		surfacev1.MethodStillStands: stands(change),
		surfacev1.MethodPublish:     result(`{"threads":[]}`),
	})
	m := integration_test.NewModel(t, integration_test.Script{})

	code, _, stderr := reviewOnHost(t, settingsPath, m.Provider, h)

	require.Equal(t, 0, code, stderr)
	recheck := m.Requests(integration_test.RecheckTask(review.LensCorrectness))[0].Opening
	require.Len(t, recheck, 3)
	assert.Contains(t, recheck[1].Text, "On the change, from ann, the change's author:\nThe caller rounds.")
	assert.Contains(t, recheck[2].Text, string(first.Findings[0].ID))
	specialist := m.Requests(integration_test.LensTask(review.LensCorrectness, "p1"))[0].Opening
	assert.Equal(t, specialist[0], recheck[0])
	for _, opening := range [][]inference.Segment{specialist, m.ScoutRequests()[0].Opening} {
		for _, segment := range opening {
			assert.NotContains(t, segment.Text, "The caller rounds.")
		}
	}
}

// A lens turned on since has examined nothing, so the whole change is examined,
// even right after a review that ran no lens.
func TestUnmoved_ALensTurnedOnSinceExaminesTheWholeChange(t *testing.T) {
	const testsOff = "rules: {lenses: {off: [tests]}}\n"
	push := func(t *testing.T, fixture *integration_test.Repository, _ string) {
		fixture.Write("NOTES.md", "Amounts are named.\n")
		fixture.Commit("Say so")
	}
	reReview := func(t *testing.T, _ *integration_test.Repository, path string) {
		// Transcripts are named by the second, so each review has its own settings.
		withoutTests, _ := operatorSettingsWith(t, testsOff)
		reviewAgain(t, &integration_test.Model{Provider: inference.NewMockProvider(t)}, "--settings", withoutTests, "--previous", path, "--artifact", path)
		require.Equal(t, review.ScopeDelta, writtenArtifact(t, path).Plan.Scope)
	}
	for name, between := range map[string]func(t *testing.T, fixture *integration_test.Repository, path string){
		"on an unmoved change":          func(*testing.T, *integration_test.Repository, string) {},
		"after a push":                  push,
		"right after a re-review of it": reReview,
		"after a re-review, then a push": func(t *testing.T, f *integration_test.Repository, path string) {
			reReview(t, f, path)
			push(t, f, path)
		},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := featureBranch(t)
			t.Chdir(fixture.Dir)
			earlierPath, latestPath := filepath.Join(t.TempDir(), "earlier.json"), filepath.Join(t.TempDir(), "latest.json")
			withoutTests, _ := operatorSettingsWith(t, testsOff)
			reviewAgain(t, integration_test.NewModel(t, integration_test.Script{Scout: func(integration_test.Turn) inference.Response {
				return integration_test.Call("submit_plan", `{"intent":"Name the amount.","risks":[],"partitions":[{"questions":["Is it right?"],"lenses":["correctness","security","intent_and_scope"]}],`+
					`"generated":[{"path":"gen/x_pb2.py","decision":"review"}]}`)
			}}), "--settings", withoutTests, "--artifact", earlierPath)
			between(t, fixture, earlierPath)
			m := integration_test.NewModel(t, integration_test.Script{})

			reviewAgain(t, m, "--previous", earlierPath, "--artifact", latestPath)

			latest := writtenArtifact(t, latestPath)
			assert.Equal(t, review.ScopeWhole, latest.Plan.Scope)
			assert.Equal(t, "the tests lens was turned on since the earlier review", latest.Plan.ScopeReason)
			assert.Empty(t, latest.Plan.ExaminedEarlier)
			assert.NotEmpty(t, m.Requests(integration_test.LensTask(review.LensTests, "p1")))
			assert.NotContains(t, m.ScoutRequests()[0].Messages[0].Content[0].Text, opening.UnchangedLine)
		})
	}
}

// The target drops the rule that left app/ out, so the file is examined for
// the first time though the change has not moved.
func TestUnmoved_AFileNoLongerExcludedIsTheOnlyOneExamined(t *testing.T) {
	fixture := featureBranchOff(t, map[string]string{".panel.yaml": "version: 1\nexclude: [{paths: [\"app/**\"]}]\n"})
	fixture.Write("README.md", "Orders, and their totals.\n")
	fixture.Commit("Describe the totals")
	t.Chdir(fixture.Dir)
	firstPath, secondPath := filepath.Join(t.TempDir(), "first.json"), filepath.Join(t.TempDir(), "second.json")
	reviewAgain(t, integration_test.NewModel(t, integration_test.Script{}), "--artifact", firstPath)
	require.Equal(t, "app/orders.py", writtenArtifact(t, firstPath).Plan.Excluded[0].Hunk.Path)
	fixture.Git("checkout", "--quiet", "main")
	fixture.Write(".panel.yaml", "version: 1\n")
	fixture.Commit("Review app/ too")
	fixture.Git("checkout", "--quiet", "feature")

	reviewAgain(t, integration_test.NewModel(t, integration_test.Script{}), "--previous", firstPath, "--artifact", secondPath)

	second := writtenArtifact(t, secondPath)
	assert.Equal(t, writtenArtifact(t, firstPath).Change.Standing, second.Change.Standing, "only the target's tip moved")
	assert.Equal(t, "only a file the rules no longer exclude was not examined at the last complete review", second.Plan.ScopeReason)
	require.Len(t, second.Plan.Partitions, 1)
	assert.Equal(t, []string{"app/orders.py"}, pathsOf(second.Plan.Partitions[0].Hunks))
	assert.Contains(t, pathsOf(second.Plan.ExaminedEarlier), "README.md")
}
