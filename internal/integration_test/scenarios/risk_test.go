package scenarios

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/frontend/cli"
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
