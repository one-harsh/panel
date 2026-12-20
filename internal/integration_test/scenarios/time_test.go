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
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// A review that runs out of the operator's time ends incomplete and still
// publishes what it has: a lens with no time left is not started, and says
// so, rather than the whole review being lost to whatever stops it.
func TestCommand_AReviewOutOfTimeStillPublishes(t *testing.T) {
	fixture := featureBranchOff(t, nil)
	dir := t.TempDir()
	settingsPath, artifactPath := filepath.Join(dir, "panel.yaml"), filepath.Join(dir, "review.json")
	// Just past what is held back for closing and the Synthesizer, so the
	// Scout plans in its closing turns and no lens has time to start.
	require.NoError(t, os.WriteFile(settingsPath, []byte("providers: {main: {api: messages, credential_env: PANEL_SCENARIO_KEY}}\n"+
		"model: {name: some-model, provider: main}\nbudget: {token_cap: 1000000, time_limit: 5m1ms}\n"), 0o600))
	t.Setenv("PANEL_SCENARIO_KEY", "unused")
	s, publication := publishedTo(t)
	m := integration_test.NewModel(t, integration_test.Script{})
	t.Chdir(fixture.Dir)
	var stderr bytes.Buffer

	code := cli.RunWith("v1", []string{"review", "--settings", settingsPath, "--artifact", artifactPath}, &bytes.Buffer{}, &stderr, wired(m.Provider, s))

	require.Equal(t, 0, code, stderr.String())
	written, err := os.ReadFile(artifactPath)
	require.NoError(t, err)
	var artifact review.Artifact
	require.NoError(t, json.Unmarshal(written, &artifact))
	require.Len(t, artifact.Plan.Partitions, 1)
	require.Len(t, artifact.Coverage.Shortfalls, 4)
	for _, shortfall := range artifact.Coverage.Shortfalls {
		assert.Equal(t, "the review ran out of time", shortfall.Reason)
	}
	assert.Empty(t, m.Requests(integration_test.LensTask(review.LensCorrectness, "p1")), "no lens was started")
	assert.Equal(t, review.OutcomeIncomplete, artifact.Verdict.Outcome)
	published := publication.publication()
	require.Len(t, published.Shortfalls, 4, "every shortfall crosses to the terminal")
	assert.Equal(t, "the review ran out of time", published.Shortfalls[0].Reason)
	assert.Equal(t, surfacev1.OutcomeIncomplete, published.Verdict.Outcome)
}
