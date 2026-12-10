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

func TestMust_AMissingCharterStopsPanel(t *testing.T) {
	assert.Panics(t, func() { must(instruction.Embedded(embed.FS{}, "missing.md")) })
}
