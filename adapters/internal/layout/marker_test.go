package layout

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Threads already opened hold this text.
func TestThreadMarker_KeepsItsText(t *testing.T) {
	assert.Equal(t, "<!-- panel:finding:9f2c-p1-tests-1 -->", ThreadMarker("9f2c-p1-tests-1"))
}

func TestThreadMarker_GivesTheFindingBackWhateverItsIdHolds(t *testing.T) {
	for _, id := range []string{"9f2c-p1-tests-1", "--> <b> a\nb%"} {
		marker := ThreadMarker(id)
		assert.NotContains(t, marker[4:len(marker)-3], ">")

		got, ok := FindingOf("**Blocking**\r\n\r\n" + marker)
		assert.True(t, ok)
		assert.Equal(t, id, got)
	}
	quoting := "```\n" + ThreadMarker("quoted") + "\n```\n\n" + ThreadMarker("own")
	got, ok := FindingOf(quoting)
	assert.True(t, ok)
	assert.Equal(t, "own", got, "a comment quoting a marker still names its own finding")
	_, ok = FindingOf(ThreadMarker("quoted") + "\n\nand more")
	assert.False(t, ok, "a marker a finding quotes is not its own")
}
