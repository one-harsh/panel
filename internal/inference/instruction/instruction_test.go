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
	text, err := Embedded(testdata, "testdata/charter.md")

	require.NoError(t, err)
	assert.Equal(t, "Examine the change.\n", text.String())
}

func TestEmbedded_AFileThatWasNotCompiledInIsAnError(t *testing.T) {
	_, err := Embedded(testdata, "testdata/missing.md")

	assert.ErrorContains(t, err, "testdata/missing.md")
}

func TestText_IsEmptyUntilMade(t *testing.T) {
	assert.Empty(t, Text{}.String())
}
