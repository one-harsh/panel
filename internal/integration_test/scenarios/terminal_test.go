package scenarios

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/frontend/cli"
	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules/settings"
)

// The real panel-terminal, built from its module, which the scenario names in
// place of the one beside Panel's executable.
func builtTerminal(t *testing.T) string {
	t.Helper()
	module, err := filepath.Abs(filepath.Join("..", "..", "..", "adapters", "terminal"))
	require.NoError(t, err)
	program := filepath.Join(t.TempDir(), "panel-terminal")
	build := exec.Command("go", "build", "-o", program, "./cmd/panel-terminal")
	build.Dir = module
	output, err := build.CombinedOutput()
	require.NoError(t, err, string(output))
	return program
}

func wiredToTerminal(provider inference.Provider, program string) cli.Wire {
	return func(_ settings.Settings, stderr io.Writer, logger *logging.Logger) (cli.Wiring, error) {
		return cli.Wiring{Runner: directRunner(provider, logger), Terminal: cli.TerminalAt(program, stderr)}, nil
	}
}

// What Panel hands panel-terminal goes where the scenario can see that it is
// removed.
func privateTemp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	// The temporary directory is TMPDIR's on unix and TMP's or TEMP's on
	// Windows, so the removal is checked on both.
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, dir)
	}
	return dir
}

func TestTerminal_PanelTerminalShowsTheReviewAndWritesItsReport(t *testing.T) {
	program := builtTerminal(t)
	fixture := featureBranch(t)
	settingsPath, transcripts := operatorSettingsWith(t, "trailer: powered by [GraphN](https://graphn.ai)\n")
	artifactPath := filepath.Join(t.TempDir(), "review.json")
	reportPath := filepath.Join(t.TempDir(), "review.md")
	temp := privateTemp(t)
	t.Chdir(fixture.Dir)
	var stdout, stderr bytes.Buffer

	code := cli.RunWith("v1", []string{"review", "--settings", settingsPath, "--artifact", artifactPath, "--report", reportPath}, &stdout, &stderr,
		wiredToTerminal(answering(t), program))

	require.Equal(t, 0, code, stderr.String())
	assert.Empty(t, stderr.String())
	var artifact review.Artifact
	require.NoError(t, json.Unmarshal([]byte(read(t, filepath.Dir(artifactPath), "review.json")), &artifact))
	assert.Equal(t, fixture.Git("rev-parse", "feature"), string(artifact.Change.Standing.Head))
	assert.Equal(t, "Name the amount\n\nSo the total reads plainly.", artifact.Change.Description, "the description crosses through panel-terminal whole")
	assert.Equal(t, review.OutcomeBlocked, artifact.Verdict.Outcome)

	report := read(t, filepath.Dir(reportPath), "review.md")
	assert.True(t, strings.HasPrefix(report, "# Blocked"), report)
	assert.Contains(t, report, "## Blocking (1)\n\n### `app/orders.py:2–3`")
	assert.True(t, strings.HasSuffix(report, "\n\n<sub>powered by [GraphN](https://graphn.ai)</sub>\n"), "the operator's trailer ends the report")
	for _, finding := range artifact.Findings {
		assert.NotContains(t, report, string(finding.ID), "an identifier is Panel's bookkeeping, not the reader's")
	}
	info, err := os.Stat(reportPath)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	entries, err := os.ReadDir(transcripts)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	shown, transcript, found := strings.Cut(stdout.String(), "\nTranscript: ")
	require.True(t, found, stdout.String())
	assert.Equal(t, filepath.Join(transcripts, entries[0].Name())+"\n", transcript)
	assert.True(t, strings.HasPrefix(strings.TrimSpace(shown), "# Blocked"), shown)
	assert.Contains(t, shown, "app/orders.py:2–3")
	assert.Contains(t, shown, "powered by", "the operator's trailer ends what is shown")
	assert.NotContains(t, shown, "\x1b", "plain, since standard output is no terminal")
	left, err := os.ReadDir(temp)
	require.NoError(t, err)
	assert.Empty(t, left, "what Panel handed panel-terminal is removed")
}

// A review from the command line is of the commit its head named when it
// started; a head that moves while it runs is said after the report.
func TestTerminal_AHeadThatMovedWhileItWasReviewedIsSaidAfterTheReport(t *testing.T) {
	program := builtTerminal(t)
	fixture := featureBranch(t)
	reviewed := fixture.Git("rev-parse", "HEAD")
	settingsPath, _ := operatorSettings(t)
	var moved sync.Once
	var now string
	m := integration_test.NewModel(t, integration_test.Script{
		Lens: func(review.Lens, review.PartitionID, integration_test.Turn) inference.Response {
			moved.Do(func() {
				fixture.Write("app/later.py", "LATER = 1\n")
				now = fixture.Commit("Commit while the review runs")
			})
			return integration_test.Call("finish", `{}`)
		},
	})
	privateTemp(t)
	t.Chdir(fixture.Dir)
	var stdout, stderr bytes.Buffer

	code := cli.RunWith("v1", []string{"review", "--settings", settingsPath}, &stdout, &stderr, wiredToTerminal(m.Provider, program))

	require.Equal(t, 0, code, stderr.String())
	shown, _, found := strings.Cut(stdout.String(), "\nTranscript: ")
	require.True(t, found, stdout.String())
	notice := "\nHEAD has moved to " + now[:12] + " since; this review is of " + reviewed[:12] + ".\n"
	assert.True(t, strings.HasSuffix(shown, notice), "the report, then the notice: %q", shown)
	assert.True(t, strings.HasPrefix(strings.TrimSpace(shown), "# Approvable"), shown)
}
