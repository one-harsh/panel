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

// A Specialist that finds its own blocking finding wrong retracts it: the
// finding neither stands nor blocks, and the artifact keeps it with why.
func TestCommand_ARetractedFindingLeavesTheReview(t *testing.T) {
	fixture := featureBranchOff(t, map[string]string{"app/pricing.py": "RATE = 10\nFLOOR = 1\n"})
	head := strings.TrimSpace(fixture.Git("rev-parse", "--short=7", "HEAD"))
	settingsPath, _ := operatorSettings(t)
	artifactPath := filepath.Join(t.TempDir(), "review.json")
	s, terminal := publishedTo(t)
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
				return integration_test.Call("retract_finding", `{"id":"`+head+"-"+string(partition)+`-correctness-1","reason":"the floor is applied by the caller"}`)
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
	require.Len(t, artifact.Retracted, 1)
	assert.Equal(t, review.SeverityBlocking, artifact.Retracted[0].Severity)
	assert.Equal(t, "the floor is applied by the caller", artifact.Retracted[0].Reason)
	assert.Empty(t, terminal.publication().Findings, "a retracted finding is kept in the artifact, never published")
}

// A Specialist that corrects its blocking finding to an advisory one leaves
// only the correction standing, and the artifact keeps the blocker it
// replaced, so a softened finding is never silently lost.
func TestCommand_AFindingReplacedByItsSpecialistLeavesOnlyTheCorrectionStanding(t *testing.T) {
	fixture := featureBranchOff(t, map[string]string{"app/pricing.py": "RATE = 10\nFLOOR = 1\n"})
	head := strings.TrimSpace(fixture.Git("rev-parse", "--short=7", "HEAD"))
	settingsPath, _ := operatorSettings(t)
	artifactPath := filepath.Join(t.TempDir(), "review.json")
	s, terminal := publishedTo(t)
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
				correction := strings.TrimSuffix(finding("advisory", "app/pricing.py", 1, 2), "}") + `,"replaces":"` + head + "-" + string(partition) + `-correctness-1"}`
				return integration_test.Call("record_finding", correction)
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
	require.Len(t, artifact.Findings, 1)
	assert.Equal(t, review.SeverityAdvisory, artifact.Findings[0].Severity)
	assert.Equal(t, review.OutcomeApprovableWithAdvisories, artifact.Verdict.Outcome)
	require.Len(t, artifact.Retracted, 1)
	assert.Equal(t, review.SeverityBlocking, artifact.Retracted[0].Severity)
	assert.Equal(t, artifact.Findings[0].ID, artifact.Retracted[0].ReplacedBy)
	published := terminal.publication().Findings
	require.Len(t, published, 1, "only the correction is published")
	assert.Equal(t, string(artifact.Findings[0].ID), published[0].ID)
}
