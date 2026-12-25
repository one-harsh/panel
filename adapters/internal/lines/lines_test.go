package lines

import (
	"testing"

	"github.com/stretchr/testify/assert"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func TestNearest_IsWhatTheFirstBlockTouchedHoldsOrElseTheNearestLineShown(t *testing.T) {
	blocks := []Range{{Start: 10, End: 20}, {Start: 40, End: 50}}
	for name, tc := range map[string]struct {
		start, end int
		want       Range
	}{
		"inside a block":            {12, 14, Range{Start: 12, End: 14}},
		"running past its end":      {18, 30, Range{Start: 18, End: 20}},
		"starting before it":        {30, 44, Range{Start: 40, End: 44}},
		"across both":               {15, 45, Range{Start: 15, End: 20}},
		"before every block":        {1, 4, Range{Start: 10, End: 10}},
		"between, nearer the first": {23, 24, Range{Start: 20, End: 20}},
		"between, nearer the next":  {35, 37, Range{Start: 40, End: 40}},
		"after every block":         {90, 95, Range{Start: 50, End: 50}},
	} {
		t.Run(name, func(t *testing.T) {
			anchor := surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, StartLine: &tc.start, EndLine: &tc.end}
			assert.Equal(t, tc.want, Nearest(anchor, blocks))
		})
	}
}
