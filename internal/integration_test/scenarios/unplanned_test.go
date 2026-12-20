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
	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/review"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func TestCommand_AReviewWhoseScoutRanOutStillPublishes(t *testing.T) {
	fixture := featureBranchOff(t, nil)
	dir := t.TempDir()
	settingsPath, artifactPath := filepath.Join(dir, "panel.yaml"), filepath.Join(dir, "review.json")
	require.NoError(t, os.WriteFile(settingsPath, []byte("providers: {main: {api: messages, credential_env: PANEL_SCENARIO_KEY}}\n"+
		"model: {name: some-model, provider: main}\nbudget: {token_cap: 1000000}\n"), 0o600))
	t.Setenv("PANEL_SCENARIO_KEY", "unused")
	s, publication := publishedTo(t)
	m := integration_test.NewModel(t, integration_test.Script{
		// The Scout reads and never plans; its first read spends its budget.
		Scout: func(integration_test.Turn) inference.Response {
			read := integration_test.Call("read_file", `{"path":"app/orders.py"}`)
			read.Usage.InputTokens = 200_000
			return read
		},
	})
	t.Chdir(fixture.Dir)
	var stderr bytes.Buffer

	code := cli.RunWith("v1", []string{"review", "--settings", settingsPath, "--artifact", artifactPath}, &bytes.Buffer{}, &stderr, wired(m.Provider, s))

	require.Equal(t, 0, code, stderr.String())
	written, err := os.ReadFile(artifactPath)
	require.NoError(t, err)
	var artifact review.Artifact
	require.NoError(t, json.Unmarshal(written, &artifact))
	assert.Empty(t, artifact.Plan.Partitions)
	require.Len(t, artifact.Coverage.Shortfalls, 1)
	assert.Equal(t, "the Scout did not plan the review (its budget ran out before it finished)", artifact.Coverage.Shortfalls[0].Reason)
	assert.NotEmpty(t, artifact.Coverage.Shortfalls[0].Hunks, "every changed hunk is listed as not examined")
	assert.Equal(t, review.OutcomeIncomplete, artifact.Verdict.Outcome)
	published := publication.publication()
	require.Len(t, published.Shortfalls, 1)
	assert.Equal(t, artifact.Coverage.Shortfalls[0].Reason, published.Shortfalls[0].Reason)
	assert.Equal(t, surfacev1.OutcomeIncomplete, published.Verdict.Outcome)
	assert.Empty(t, m.Requests(integration_test.LensTask(review.LensCorrectness, "p1")), "with no plan, no lens runs")
}
