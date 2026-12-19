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
)

// A Specialist that finds its own blocking finding wrong withdraws it, and
// the review no longer holds it: the finding neither stands nor blocks.
func TestCommand_AWithdrawnFindingLeavesTheReview(t *testing.T) {
	fixture := featureBranchOff(t, map[string]string{"app/pricing.py": "RATE = 10\nFLOOR = 1\n"})
	settingsPath, _ := operatorSettings(t)
	artifactPath := filepath.Join(t.TempDir(), "review.json")
	s, _ := publishedTo(t)
	m := integration_test.NewModel(t, integration_test.Script{
		Lens: func(lens review.Lens, partition review.PartitionID, turn integration_test.Turn) inference.Response {
			if lens != review.LensCorrectness {
				return integration_test.Call("finish", `{}`)
			}
			switch turn.Number {
			case 1:
				return integration_test.Call("read_file", `{"path":"app/pricing.py"}`)
			case 2:
				return integration_test.Call("record_finding", finding("blocking", "app/pricing.py", 1, 2))
			case 3:
				return integration_test.Call("withdraw_finding", `{"id":"`+string(partition)+`-correctness-1","reason":"the floor is applied by the caller"}`)
			}
			return integration_test.Call("finish", `{}`)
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
	assert.Empty(t, artifact.Findings)
	assert.Equal(t, review.OutcomeApprovableClean, artifact.Verdict.Outcome)
}
