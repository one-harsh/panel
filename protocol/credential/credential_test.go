package credential

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const secret = "a-credential-that-must-never-leak"

func file(t *testing.T, held string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "credential")
	require.NoError(t, os.WriteFile(path, []byte(held), 0o600))
	return path
}

func take(t *testing.T, from string) (string, error) {
	t.Helper()
	reference, err := Parse(from)
	require.NoError(t, err)
	return reference.Take()
}

func TestParse_RefusesAnythingElseWithoutQuotingIt(t *testing.T) {
	for name, text := range map[string]string{
		"nothing":                  "",
		"the credential itself":    secret,
		"the credential in place":  "[text:" + secret + "]",
		"another source":           "[vault:" + secret + "]",
		"no closing bracket":       "[env:" + secret,
		"a variable with no name":  "[env:]",
		"no variable's name":       "[env:" + secret + "]",
		"a file with no path":      "[file:]",
		"a path that is not whole": "[file:" + secret + "]",
		"a path from home":         "[file:~/" + secret + "]",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(text)

			require.ErrorContains(t, err, "[env:NAME]")
			assert.NotContains(t, err.Error(), secret)
		})
	}
}

func TestTake_FromAVariable(t *testing.T) {
	t.Setenv("PANEL_TEST_CREDENTIAL", "  "+secret+"\n")

	held, err := take(t, "[env:PANEL_TEST_CREDENTIAL]")

	require.NoError(t, err)
	assert.Equal(t, secret, held)
}

func TestTake_AVariableThatHoldsNothingIsNamed(t *testing.T) {
	t.Setenv("PANEL_TEST_CREDENTIAL", " \n")

	for _, name := range []string{"PANEL_TEST_CREDENTIAL", "PANEL_TEST_CREDENTIAL_NOT_SET"} {
		_, err := take(t, "[env:"+name+"]")

		assert.ErrorContains(t, err, name)
	}
}

func TestTake_DeletesTheFileOnceRead(t *testing.T) {
	path := file(t, secret+"\n")

	held, err := take(t, "[file:"+path+"]")

	require.NoError(t, err)
	assert.Equal(t, secret, held)
	assert.NoFileExists(t, path)
}

func TestTake_AFileThatCannotBeDeletedIsRefusedWithoutWhatItHolds(t *testing.T) {
	path := file(t, secret)
	dir := filepath.Dir(path)
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	held, err := take(t, "[file:"+path+"]")

	require.ErrorContains(t, err, "deleting it once read")
	assert.Empty(t, held)
	assert.NotContains(t, err.Error(), secret)
}

func TestTake_AFileThatHoldsNothingIsNamed(t *testing.T) {
	empty, absent := file(t, "\n"), filepath.Join(t.TempDir(), "absent")

	_, err := take(t, "[file:"+empty+"]")
	assert.ErrorContains(t, err, empty)

	_, err = take(t, "[file:"+absent+"]")
	assert.ErrorIs(t, err, os.ErrNotExist)
	assert.ErrorContains(t, err, absent)
}
