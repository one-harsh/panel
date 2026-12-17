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

// A lens refused for citing code it had not read, and told to read it and
// record the finding again, leaves the review complete once it reads it,
// whether it records the finding again or not; a claim it never backs by
// reading still makes the review incomplete.
func TestCommand_ARefusedClaimCountsOnlyIfItsCodeStaysUnread(t *testing.T) {
	for name, tc := range map[string]struct {
		reads, again bool
		outcome      review.Outcome
		findings     int
	}{
		"read then recorded again": {reads: true, again: true, outcome: review.OutcomeBlocked, findings: 1},
		"read then dropped":        {reads: true, outcome: review.OutcomeApprovableClean},
		"never read":               {outcome: review.OutcomeIncomplete},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := featureBranchOff(t, map[string]string{"app/pricing.py": "RATE = 10\nFLOOR = 1\n"})
			settingsPath, _ := operatorSettings(t)
			artifactPath := filepath.Join(t.TempDir(), "review.json")
			s, _ := publishedTo(t)
			m := integration_test.NewModel(t, integration_test.Script{
				Lens: func(lens review.Lens, _ review.PartitionID, turn integration_test.Turn) inference.Response {
					if lens != review.LensCorrectness {
						return integration_test.Call("finish", `{}`)
					}
					switch {
					case turn.Number == 1:
						return integration_test.Call("record_finding", finding("blocking", "app/pricing.py", 1, 2))
					case turn.Number == 2 && tc.reads:
						return integration_test.Call("read_file", `{"path":"app/pricing.py"}`)
					case turn.Number == 3 && tc.again:
						return found("blocking", "app/pricing.py", 1, 2)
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
			assert.Equal(t, tc.outcome, artifact.Verdict.Outcome)
			assert.Len(t, artifact.Findings, tc.findings)
			if tc.reads {
				assert.Empty(t, artifact.Coverage.Shortfalls)
			} else {
				require.Len(t, artifact.Coverage.Shortfalls, 1)
				assert.Equal(t, "a claim cited code its lens had not read", artifact.Coverage.Shortfalls[0].Reason)
			}
		})
	}
}
