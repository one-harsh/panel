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
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/review"
)

// A renamed file is examined like any other, whether it was only moved or
// moved and edited, and the guidance of the directory it left still applies.
func TestCommand_RenamedFilesAreExaminedUnderTheRulesOfWhereTheyWere(t *testing.T) {
	fixture := integration_test.NewRepository(t)
	fixture.Write("auth/REVIEW.md", "Check every session is expired on logout.\n")
	fixture.Write("auth/session.py", "def start(user):\n    return {'user': user}\n")
	helpers := "def clamp(n):\n    return max(0, n)\n\n\ndef double(n):\n    return 2 * n\n\n\ndef half(n):\n    return n / 2\n"
	fixture.Write("lib/helpers.py", helpers)
	fixture.Commit("base")
	fixture.Git("checkout", "--quiet", "-b", "feature")
	fixture.Git("mv", "auth/session.py", "session.py")
	fixture.Git("rm", "--quiet", "lib/helpers.py")
	fixture.Write("util/helpers.py", strings.Replace(helpers, "max(0, n)", "max(0, min(n, 100))", 1))
	fixture.Commit("Move the session out of auth, and cap clamp at 100")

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
	assert.Empty(t, artifact.Coverage.Shortfalls, "every partition was prepared and examined")
	require.Len(t, artifact.Plan.Partitions, 1)
	var moved []string
	for _, hunk := range artifact.Plan.Partitions[0].Hunks {
		if hunk.OldPath != "" {
			moved = append(moved, hunk.OldPath+" -> "+hunk.Path)
		}
	}
	assert.ElementsMatch(t, []string{"auth/session.py -> session.py", "lib/helpers.py -> util/helpers.py"}, moved)

	requests := m.Requests(integration_test.LensTask(review.LensCorrectness, "p1"))
	require.NotEmpty(t, requests)
	var opening strings.Builder
	for _, segment := range requests[0].Opening {
		opening.WriteString(segment.Text)
	}
	assert.Contains(t, opening.String(), "Check every session is expired on logout.", "auth/REVIEW.md still guides the file moved out of auth/")
	assert.Contains(t, opening.String(), "rename from auth/session.py", "the file only moved reaches the lens")
}
