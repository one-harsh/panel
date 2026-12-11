package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/one-harsh/panel/internal/rules/settings"
)

func TestRun_TheVersionOrAMistakenCommand(t *testing.T) {
	for name, tc := range map[string]struct {
		args   []string
		code   int
		stdout string
		stderr string
	}{
		"the version":            {[]string{"--version"}, exitReviewed, "panel v1.2.3\n", ""},
		"no command":             {nil, exitMisuse, "", "panel: no command given; try panel review\n"},
		"an unknown command":     {[]string{"approve"}, exitMisuse, "", "panel: \"approve\" is not a command; try panel review\n"},
		"an unknown flag":        {[]string{"--colour"}, exitMisuse, "", "flag provided but not defined: -colour"},
		"two heads":              {[]string{"review", "a", "b"}, exitMisuse, "", "usage: panel review [flags] [head]"},
		"an unknown review flag": {[]string{"review", "--colour"}, exitMisuse, "", "flag provided but not defined: -colour"},
	} {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer

			code := Run("v1.2.3", tc.args, &stdout, &stderr)

			assert.Equal(t, tc.code, code)
			assert.Equal(t, tc.stdout, stdout.String())
			assert.Contains(t, stderr.String(), tc.stderr)
		})
	}
}

func TestRun_ReviewWithoutSettingsIsMisuse(t *testing.T) {
	t.Setenv(settings.PathEnv, "")
	var stdout, stderr bytes.Buffer

	code := Run("v1.2.3", []string{"review"}, &stdout, &stderr)

	assert.Equal(t, exitMisuse, code)
	assert.Contains(t, stderr.String(), "panel: no settings file")
}

func TestRun_SettingsThatDoNotLoadAreMisuse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel.yaml")
	assert.NoError(t, os.WriteFile(path, []byte("model: ["), 0o600))
	var stderr bytes.Buffer

	code := Run("v1.2.3", []string{"review", "--settings", path}, &bytes.Buffer{}, &stderr)

	assert.Equal(t, exitMisuse, code)
	assert.Contains(t, stderr.String(), "panel: settings "+path)
}

func TestRun_AnUnknownLogLevelIsMisuse(t *testing.T) {
	var stderr bytes.Buffer

	code := Run("v1.2.3", []string{"review", "--log-level", "chatty"}, &bytes.Buffer{}, &stderr)

	assert.Equal(t, exitMisuse, code)
	assert.Contains(t, stderr.String(), "panel: ")
}

func TestIsTerminal_ABufferIsNotOne(t *testing.T) {
	assert.False(t, isTerminal(&bytes.Buffer{}))
	file, err := os.CreateTemp(t.TempDir(), "out")
	assert.NoError(t, err)
	assert.False(t, isTerminal(file))
}

func TestRun_HelpSaysWhatEachExitStatusMeans(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"review", "--help"}} {
		var stderr bytes.Buffer

		code := Run("v1.2.3", args, &bytes.Buffer{}, &stderr)

		assert.Equal(t, exitReviewed, code, args)
		assert.Contains(t, stderr.String(), "usage: panel review [flags] [head]")
		assert.Contains(t, stderr.String(), "Exit status: 0 when a review was recorded, whatever its verdict; 1 when nothing was reviewed; 2 when the command was misused.")
	}
}
