package scenarios

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/frontend/cli"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/review"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func reviewLarge(t *testing.T, fixture *integration_test.Repository, m *integration_test.Model) (review.Artifact, surfacev1.Publication) {
	t.Helper()
	t.Chdir(fixture.Dir)
	settingsPath, _ := operatorSettings(t)
	launcher, surface := publishedTo(t)
	artifactPath := filepath.Join(t.TempDir(), "review.json")
	var stderr bytes.Buffer
	code := cli.RunWith("v1", []string{"review", "--settings", settingsPath, "--artifact", artifactPath}, &bytes.Buffer{}, &stderr, wired(m.Provider, launcher))
	require.Equal(t, 0, code, stderr.String())
	return writtenArtifact(t, artifactPath), surface.publication()
}

// Nothing is silently lost: a change too large to plan is published, never as
// approvable, with every changed hunk listed.
func TestLarge_AChangeTooLargeToPlanIsPublishedWithEveryHunkNotExamined(t *testing.T) {
	fixture := featureBranch(t)
	const files = 300
	for i := range files {
		fixture.Write(fmt.Sprintf("%s%04d.txt", strings.Repeat(strings.Repeat("d", 200)+"/", 3), i), "one line\n")
	}
	fixture.Commit("Import the files")
	m := integration_test.NewModel(t, integration_test.Script{})

	artifact, published := reviewLarge(t, fixture, m)

	assert.Empty(t, m.ScoutRequests(), "no persona runs")
	require.Len(t, artifact.Coverage.Shortfalls, 1)
	assert.Contains(t, artifact.Coverage.Shortfalls[0].Reason, "the Scout did not plan the review (the change is too large to read whole")
	assert.Len(t, artifact.Coverage.Shortfalls[0].Hunks, files+4)
	assert.Equal(t, review.OutcomeIncomplete, artifact.Verdict.Outcome)
	assert.Equal(t, surfacev1.OutcomeIncomplete, published.Verdict.Outcome)
	require.Len(t, published.Shortfalls, 1)
	assert.Len(t, published.Shortfalls[0].Hunks, files+4)
}
