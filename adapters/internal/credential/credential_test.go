package credential

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const secret = "a-credential-that-must-never-leak"

func file(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "credential")
	require.NoError(t, os.WriteFile(path, []byte(secret), 0o600))
	return path
}

func TestTake_DeletesTheFileOnceRead(t *testing.T) {
	path := file(t)

	held, err := Take(path)

	require.NoError(t, err)
	assert.Equal(t, secret, string(held))
	assert.NoFileExists(t, path)
}

func TestTake_AFileThatCannotBeDeletedIsRefusedWithoutWhatItHolds(t *testing.T) {
	path := file(t)
	dir := filepath.Dir(path)
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	held, err := Take(path)

	require.ErrorContains(t, err, "deleting it once read")
	assert.Nil(t, held)
	assert.NotContains(t, err.Error(), secret)
}

func TestTake_AFileThatIsNotThereIsNamed(t *testing.T) {
	_, err := Take(filepath.Join(t.TempDir(), "absent"))

	require.ErrorIs(t, err, os.ErrNotExist)
	assert.ErrorContains(t, err, "absent")
}
