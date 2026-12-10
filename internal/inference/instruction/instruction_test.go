package instruction

import (
	"embed"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

//go:embed testdata
var testdata embed.FS

func TestOf_KeepsTheConstantAsWritten(t *testing.T) {
	const charter = "Examine the change."

	assert.Equal(t, "Examine the change.", Of(charter).String())
}

func TestEmbedded_ReadsAFileCompiledIntoPanel(t *testing.T) {
	text, err := Embedded(testdata, "testdata/first.md")

	require.NoError(t, err)
	assert.Equal(t, "Examine the change.", text.String())
}

func TestEmbedded_JoinsFilesInTheOrderNamed(t *testing.T) {
	text, err := Embedded(testdata, "testdata/second.md", "testdata/first.md")

	require.NoError(t, err)
	assert.Equal(t, "Then this.\n\nExamine the change.", text.String())
}

func TestEmbedded_AFileThatWasNotCompiledInIsAnError(t *testing.T) {
	_, err := Embedded(testdata, "testdata/first.md", "testdata/missing.md")

	assert.ErrorContains(t, err, "testdata/missing.md")
}

func TestEmbedded_NamingNoFileIsAnError(t *testing.T) {
	_, err := Embedded(testdata)

	assert.Error(t, err)
}

func TestText_IsEmptyUntilMade(t *testing.T) {
	assert.Empty(t, Text{}.String())
}
