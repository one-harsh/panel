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

func TestCommand_ARefusedClaimCountsOnlyIfItsCodeStaysUnread(t *testing.T) {
	for name, tc := range map[string]struct {
		lines, past  int
		reads, again bool
		outcome      review.Outcome
		findings     int
	}{
		"shown then recorded again":  {lines: 2, again: true, outcome: review.OutcomeBlocked, findings: 1},
		"shown then dropped":         {lines: 2, outcome: review.OutcomeApprovableClean},
		"read then recorded again":   {lines: 80, reads: true, again: true, outcome: review.OutcomeBlocked, findings: 1},
		"read then dropped":          {lines: 80, reads: true, outcome: review.OutcomeApprovableClean},
		"never read":                 {lines: 80, outcome: review.OutcomeIncomplete},
		"citing past the file's end": {lines: 80, past: 5, outcome: review.OutcomeApprovableClean},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := featureBranchOff(t, map[string]string{"app/pricing.py": strings.Repeat("RATE = 10\n", tc.lines)})
			settingsPath, _ := operatorSettings(t)
			artifactPath := filepath.Join(t.TempDir(), "review.json")
			s, _ := publishedTo(t)
			m := integration_test.NewModel(t, integration_test.Script{
				Lens: func(lens review.Lens, _ review.PartitionID, turn integration_test.Turn) inference.Response {
					if lens != review.LensCorrectness {
						return integration_test.Call("finish", `{}`)
					}
					switch {
					case turn.Number == 1 && tc.past > 0:
						return integration_test.Call("record_finding", finding("blocking", "app/pricing.py", tc.lines+1, tc.lines+tc.past))
					case turn.Number == 1:
						return integration_test.Call("record_finding", finding("blocking", "app/pricing.py", 1, tc.lines))
					case turn.Number == 2 && tc.reads:
						return integration_test.Call("read_file", `{"path":"app/pricing.py"}`)
					case tc.again && (turn.Number == 3 || turn.Number == 2 && !tc.reads):
						return found("blocking", "app/pricing.py", 1, tc.lines)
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
			if tc.outcome != review.OutcomeIncomplete {
				assert.Empty(t, artifact.Coverage.Shortfalls)
			} else {
				require.Len(t, artifact.Coverage.Shortfalls, 1)
				assert.Equal(t, "a claim cited code its lens had not read", artifact.Coverage.Shortfalls[0].Reason)
			}
		})
	}
}
