package scenarios

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/frontend/cli"
	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/review"
)

// What lenses that finish leave of their shares goes to a lens that ran out,
// so it examines on and finishes rather than falling short.
func TestCommand_ALensThatRunsOutIsGivenWhatOthersLeft(t *testing.T) {
	fixture := featureBranchOff(t, nil)
	dir := t.TempDir()
	settingsPath, artifactPath := filepath.Join(dir, "panel.yaml"), filepath.Join(dir, "review.json")
	require.NoError(t, os.WriteFile(settingsPath, []byte("providers: {main: {api: messages, credential_env: PANEL_SCENARIO_KEY}}\n"+
		"model: {name: some-model, provider: main}\nbudget: {token_cap: 1000000}\n"), 0o600))
	t.Setenv("PANEL_SCENARIO_KEY", "unused")
	s, _ := publishedTo(t)
	m := integration_test.NewModel(t, integration_test.Script{
		Lens: func(lens review.Lens, _ review.PartitionID, turn integration_test.Turn) inference.Response {
			if lens != review.LensCorrectness || turn.Number > 1 {
				return integration_test.Call("finish", `{}`)
			}
			// One read that spends the lens's whole share.
			spent := integration_test.Call("read_file", `{"path":"app/orders.py"}`)
			spent.Usage.InputTokens = 150_000
			return spent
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
	assert.Empty(t, artifact.Coverage.Shortfalls)
	assert.Equal(t, review.OutcomeApprovableClean, artifact.Verdict.Outcome)

	requests := m.Requests(integration_test.LensTask(review.LensCorrectness, "p1"))
	require.Len(t, requests, 2)
	last := requests[1].Messages[len(requests[1].Messages)-1]
	var told bool
	for _, block := range last.Content {
		told = told || (block.Kind == inference.BlockText && strings.HasPrefix(block.Text, "You have been given about ") && strings.HasSuffix(block.Text, " more tokens."))
	}
	assert.True(t, told, "the lens is told how much more it was given")
}
