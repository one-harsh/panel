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

func TestCommand_AChangeToTheRulesOrSettingsNeedsAPerson(t *testing.T) {
	settingsFile := "providers: {main: {api: messages, credential_env: PANEL_SCENARIO_KEY}}\n" +
		"model: {name: some-model, provider: main}\nbudget: {token_cap: 1000000}\n" +
		"rules: {risk: [{paths: [.github/workflows/*.yml], reason: runs the review}]}\n"
	repositoryRules := "version: 1\nexclude: [{paths: [.github/workflows/**]}]\n"
	fixture := featureBranchOff(t, map[string]string{
		".github/panel.yaml":           settingsFile,
		".github/workflows/review.yml": "on: pull_request\n",
		".panel.yaml":                  repositoryRules,
	})
	fixture.Write(".github/panel.yaml", settingsFile+"# A comment.\n")
	fixture.Write(".github/workflows/review.yml", "on: [pull_request, push]\n")
	fixture.Write(".panel.yaml", repositoryRules+"# A comment.\n")
	fixture.Commit("Change how Panel reviews")
	t.Setenv("PANEL_SCENARIO_KEY", "unused")
	artifactPath := filepath.Join(t.TempDir(), "review.json")
	s, publication := publishedTo(t)
	m := integration_test.NewModel(t, integration_test.Script{})
	t.Chdir(fixture.Dir)
	var stderr bytes.Buffer

	code := cli.RunWith("v1", []string{"review", "--settings", ".github/panel.yaml", "--artifact", artifactPath}, &bytes.Buffer{}, &stderr, wired(m.Provider, s))

	require.Equal(t, 0, code, stderr.String())
	written, err := os.ReadFile(artifactPath)
	require.NoError(t, err)
	var artifact review.Artifact
	require.NoError(t, json.Unmarshal(written, &artifact))
	var categories []string
	for _, risk := range artifact.Risks {
		if risk.Source == review.RiskFromRules {
			categories = append(categories, risk.Category)
		}
	}
	assert.Equal(t, []string{"repository_rules_changed", "operator_settings_changed", "named_by_rules"}, categories)
	assert.Equal(t, review.OutcomeNeedsPerson, artifact.Verdict.Outcome)
	assert.NotEmpty(t, m.Requests(`<assignment role="scout">
This change is examined as one partition. Submit one, without its blocks: Panel places them.

The rules already flag this change for a person; raise none of these again:
- It edits this repository's rules.
- It edits the operator's settings for this review.
- It edits a file the operator's rules name ".github/workflows/*.yml" as needing a person: "runs the review".
</assignment>`), "the Scout is told what the rules flag, so it raises none of it again")
	assert.True(t, slices.ContainsFunc(artifact.Plan.Excluded, func(e review.Exclusion) bool { return e.Hunk.Path == ".github/workflows/review.yml" }),
		"a file the rules exclude still raises its flag")
	var reasons []string
	for _, risk := range artifact.Risks {
		reasons = append(reasons, risk.Reason)
	}
	assert.Equal(t, reasons, riskReasons(publication.publication()), "every risk crosses to the terminal, with its reason")
}

func withoutIDsOrHeads(t *testing.T, risks []review.RiskFlag) []review.RiskFlag {
	t.Helper()
	bare := slices.Clone(risks)
	for i := range bare {
		if bare[i].Source == review.RiskFromScout {
			assert.Regexp(t, `^[0-9a-f]{12}-risk-\d+$`, bare[i].ID)
		} else {
			assert.Empty(t, bare[i].ID, "a risk from the rules gets no thread")
		}
		assert.Equal(t, bare[i].Source == review.RiskFromScout, bare[i].RaisedAt != "", "only a risk the Scout raised has a head it was raised at")
		bare[i].ID, bare[i].RaisedAt = "", ""
	}
	return bare
}

// Rules decide the verdict: the Scout reports effects alike, and only the one
// the rules count needs a person. The others reach the Specialists.
func TestReview_TheRulesDecideWhichReportedEffectsNeedAPerson(t *testing.T) {
	const (
		removed = `{"does":"Changes how total is worked out.","kind":"takes_away","citations":[{"path":"app/orders.py","start_line":2,"end_line":2,"at":"merge_base"}]`
		named   = `,"relied_on":{"path":"AGENTS.md","start_line":1,"end_line":1,"at":"merge_base"}`
		decided = `,"already_decided":{"path":"AGENTS.md","start_line":1,"end_line":1,"at":"merge_base","quote":"Keep pricing in app/."}`
		where   = "Changes how total is worked out (at app/orders.py lines 2–2 at the merge base). "
	)
	for name, tc := range map[string]struct {
		reported string
		risks    []review.RiskFlag
		asked    string
		outcome  review.Outcome
	}{
		"counted":                   {removed + named + `}`, []review.RiskFlag{{Source: review.RiskFromScout, Reason: "Changes how total is worked out.", Citations: []review.CodeRef{{Path: "app/orders.py", StartLine: 2, EndLine: 2, At: review.SideMergeBase}}}}, "", review.OutcomeNeedsPerson},
		"not counted":               {removed + `}`, nil, where + "Does anything still rely on what this takes away or changes?", review.OutcomeApprovableClean},
		"decided at the merge base": {removed + decided + `}`, nil, where + "Does the change stay within what AGENTS.md lines 1–1 at the merge base decides?", review.OutcomeApprovableClean},
	} {
		t.Run(name, func(t *testing.T) {
			fixture, standing := ordersChange(t)
			submitted := strings.NewReplacer(`"risks":[]`, `"risks":[`+tc.reported+`]`,
				`"decision":"exclude","source":"proto/x.proto"`, `"decision":"review"`).Replace(plan)
			m := integration_test.NewModel(t, integration_test.Script{Scout: func(integration_test.Turn) inference.Response {
				return integration_test.Call("submit_plan", submitted)
			}})

			artifact := runReview(t, m.Provider, fixture, standing)

			assert.Equal(t, tc.risks, withoutIDsOrHeads(t, artifact.Risks))
			assert.Equal(t, tc.outcome, artifact.Verdict.Outcome)
			assert.Equal(t, tc.asked != "", slices.Contains(artifact.Plan.Partitions[0].Assessment.Questions, tc.asked))
			var opening strings.Builder
			for _, segment := range m.Requests(integration_test.LensTask(review.LensCorrectness, "p1"))[0].Opening {
				opening.WriteString(segment.Text)
			}
			if tc.asked != "" {
				assert.Contains(t, opening.String(), tc.asked, "a question reaches the lens")
			}
		})
	}
}
