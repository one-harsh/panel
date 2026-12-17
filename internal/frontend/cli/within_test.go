package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A change that edits the operator's settings is flagged only if Panel knows
// where they sit in the repository, however their path was written.
func TestWithin(t *testing.T) {
	top, elsewhere := t.TempDir(), t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(top, ".github"), 0o755))
	inside := filepath.Join(top, ".github", "panel.yaml")
	outside := filepath.Join(elsewhere, "panel.yaml")
	for _, file := range []string{inside, outside} {
		require.NoError(t, os.WriteFile(file, []byte("model: {}\n"), 0o600))
	}
	linked := filepath.Join(elsewhere, "linked")
	require.NoError(t, os.Symlink(top, linked))

	for name, tc := range map[string]struct{ top, file, want string }{
		"inside":                       {top, inside, ".github/panel.yaml"},
		"inside, named through a link": {top, filepath.Join(linked, ".github", "panel.yaml"), ".github/panel.yaml"},
		"inside a linked top":          {linked, inside, ".github/panel.yaml"},
		"outside":                      {top, outside, ""},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := within(tc.top, tc.file)

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
	t.Run("a file that cannot be resolved", func(t *testing.T) {
		_, err := within(top, filepath.Join(top, "missing.yaml"))

		require.Error(t, err)
	})
	t.Run("relative to where Panel runs", func(t *testing.T) {
		t.Chdir(top)

		got, err := within(top, ".github/panel.yaml")

		require.NoError(t, err)
		assert.Equal(t, ".github/panel.yaml", got)
	})
}
