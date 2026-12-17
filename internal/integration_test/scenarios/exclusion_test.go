package scenarios

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/frontend/cli"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/review"
)

func TestCommand_WhatTheRepositorysRulesExcludeIsLeftOutByRule(t *testing.T) {
	fixture := featureBranchOff(t, map[string]string{".panel.yaml": "version: 1\n" +
		"never_skip:\n  - {paths: [\"app/**\"], lenses: [security]}\n" +
		"exclude:\n  - {paths: [\"gen/**\", \"app/**\"], reason: generated from proto}\n"})
	dir := t.TempDir()
	settingsPath, artifactPath := filepath.Join(dir, "panel.yaml"), filepath.Join(dir, "review.json")
	require.NoError(t, os.WriteFile(settingsPath, []byte("providers: {main: {api: messages, credential_env: PANEL_SCENARIO_KEY}}\n"+
		"model: {name: some-model, provider: main}\nbudget: {token_cap: 1000000}\n"), 0o600))
	t.Setenv("PANEL_SCENARIO_KEY", "unused")
	s, _ := publishedTo(t)
	m := integration_test.NewModel(t, integration_test.Script{})
	t.Chdir(fixture.Dir)
	var stderr bytes.Buffer

	code := cli.RunWith("v1", []string{"review", "--settings", settingsPath, "--artifact", artifactPath}, &bytes.Buffer{}, &stderr, wired(m.Provider, s))

	require.Equal(t, 0, code, stderr.String())
	written, err := os.ReadFile(artifactPath)
	require.NoError(t, err)
	var artifact review.Artifact
	require.NoError(t, json.Unmarshal(written, &artifact))
	assert.Contains(t, artifact.Plan.Excluded, review.Exclusion{
		Hunk:   review.Hunk{Path: "gen/x_pb2.py", NewStart: 1, NewLines: 2},
		Reason: `excluded by the repository's rules ("gen/**"): "generated from proto"`,
	})
	for _, exclusion := range artifact.Plan.Excluded {
		assert.NotEqual(t, "app/orders.py", exclusion.Hunk.Path, "security is never skipped on app/**, so it is not excluded")
	}
	assert.Contains(t, artifact.RulesNotApplied, review.RuleNotApplied{
		File: ".panel.yaml", Rule: "exclude: app/**", Reason: `the rules never skip security on "app/**"`,
	})
	assert.Empty(t, artifact.Risks, "nothing was left out on the Scout's judgement")
	assert.Equal(t, review.OutcomeApprovableClean, artifact.Verdict.Outcome)
}
