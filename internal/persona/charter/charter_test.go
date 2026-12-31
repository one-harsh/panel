package charter

import (
	"embed"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/one-harsh/panel/internal/inference/instruction"
	"github.com/one-harsh/panel/internal/review"
)

func TestSpecialists_FramesTheRoleThenGivesEveryLensInAFixedOrder(t *testing.T) {
	text := Specialists().String()

	at := -1
	for _, part := range []string{
		"# Panel", "## Your role: a Specialist",
		"### " + string(review.LensCorrectness), "### " + string(review.LensSecurity),
		"### " + string(review.LensIntentAndScope), "### " + string(review.LensTests),
	} {
		next := strings.Index(text, part)
		assert.Greater(t, next, at, part)
		at = next
	}
}

func TestScout_FramesTheRoleThenGivesTheScouts(t *testing.T) {
	text := Scout().String()

	framing, role := strings.Index(text, "# Panel"), strings.Index(text, "## Your role: the Scout")
	assert.Zero(t, framing)
	assert.Positive(t, role)
	assert.NotContains(t, text, "## Your role: a Specialist")
}

func TestReplies_FramesTheRoleThenGivesTheScoutsPartInReplies(t *testing.T) {
	text := Replies().String()

	assert.Zero(t, strings.Index(text, "# Panel"))
	assert.Positive(t, strings.Index(text, "## Your role: the Scout, answering replies on risks"))
	assert.NotContains(t, text, "## How to plan")
}

func TestAnswer_FramesTheRoleThenGivesTheScoutsPartInAnswering(t *testing.T) {
	text := Answer().String()

	assert.Zero(t, strings.Index(text, "# Panel"))
	assert.Positive(t, strings.Index(text, "## Your role: the Scout, answering a question on a change"))
	assert.NotContains(t, text, "## How to plan")
}

func TestSynthesizer_FramesTheRoleThenGivesTheSynthesizers(t *testing.T) {
	text := Synthesizer().String()

	assert.Zero(t, strings.Index(text, "# Panel"))
	assert.Positive(t, strings.Index(text, "## Your role: the Synthesizer"))
	assert.NotContains(t, text, "## Your role: the Scout")
}

func TestMust_AMissingCharterStopsPanel(t *testing.T) {
	assert.Panics(t, func() { must(instruction.Embedded(embed.FS{}, "missing.md")) })
}

// A review that re-checks gives every Specialist the re-check's part after
// what any review gives them, so what examines a partition is the same.
func TestRechecking_IsTheSpecialistsCharterThenTheRechecks(t *testing.T) {
	added, ok := strings.CutPrefix(Rechecking().String(), Specialists().String())

	assert.True(t, ok)
	assert.Contains(t, added, "## Re-checking earlier findings")
}
