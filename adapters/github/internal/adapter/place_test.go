package adapter

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func onLines(path string, start, end int) surfacev1.Anchor {
	return surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: &path, StartLine: &start, EndLine: &end}
}

func TestSpot_IsWhatTheFirstBlockTouchedHoldsOrElseTheNearestLineShown(t *testing.T) {
	blocks := []github.Lines{{Start: 10, End: 20}, {Start: 40, End: 50}}
	for name, tc := range map[string]struct {
		start, end int
		want       github.Lines
	}{
		"inside a block":            {12, 14, github.Lines{Start: 12, End: 14}},
		"running past its end":      {18, 30, github.Lines{Start: 18, End: 20}},
		"starting before it":        {30, 44, github.Lines{Start: 40, End: 44}},
		"across both":               {15, 45, github.Lines{Start: 15, End: 20}},
		"before every block":        {1, 4, github.Lines{Start: 10, End: 10}},
		"between, nearer the first": {23, 24, github.Lines{Start: 20, End: 20}},
		"between, nearer the next":  {35, 37, github.Lines{Start: 40, End: 40}},
		"after every block":         {90, 95, github.Lines{Start: 50, End: 50}},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := spot(onLines("orders.py", tc.start, tc.end), blocks)
			assert.True(t, ok)
			assert.Equal(t, tc.want, got)
		})
	}

	path := "orders.py"
	for name, anchor := range map[string]surfacev1.Anchor{
		"a whole file":     {Kind: surfacev1.AnchorKindFile, Path: &path},
		"the whole change": {Kind: surfacev1.AnchorKindChange},
	} {
		_, ok := spot(anchor, blocks)
		assert.False(t, ok, name)
	}
	_, ok := spot(onLines("elsewhere.py", 1, 2), nil)
	assert.False(t, ok, "a file the pull request shows nothing of")
}

func TestWhereabouts_AreSaidOnlyWhereTheCommentIsNotOnAllTheFindingIsAbout(t *testing.T) {
	assert.Empty(t, whereabouts(onLines("a.py", 4, 6), github.Lines{Start: 4, End: 6}, "https://x"))
	assert.Equal(t, "**About lines 4–60**, only partly in this block of the diff:\n\nhttps://x\n\n",
		whereabouts(onLines("a.py", 4, 60), github.Lines{Start: 4, End: 9}, "https://x"))
	assert.Equal(t, "**About line 80**, which this diff does not show:\n\nhttps://x\n\n",
		whereabouts(onLines("a.py", 80, 80), github.Lines{Start: 9, End: 9}, "https://x"))
}

func TestLinkTo_KeepsEveryCharacterOfAPathInsideTheAddress(t *testing.T) {
	const web = "https://github.com/acme/shop"

	assert.Equal(t, web+"/blob/9f2c/app/orders.py#L4-L6", linkTo(web, "9f2c", onLines("app/orders.py", 4, 6)))
	assert.Equal(t, web+"/blob/9f2c/a%20%28b%29%3Fc%23d%5D/%3Ci%3E.py#L4", linkTo(web, "9f2c", onLines("a (b)?c#d]/<i>.py", 4, 4)))
	assert.Equal(t, web+"/blob/9f2c/README.md?plain=1#L4", linkTo(web, "9f2c", onLines("README.md", 4, 4)))
	assert.Empty(t, linkTo(web, "9f2c", surfacev1.Anchor{Kind: surfacev1.AnchorKindChange}))
}

func TestThreadMarker_GivesTheFindingBackWhateverItsIdHolds(t *testing.T) {
	for _, id := range []string{"9f2c-p1-tests-1", "--> <b> a\nb%"} {
		marker := threadMarkerOf(id)
		assert.NotContains(t, marker[4:len(marker)-3], ">")

		got, ok := findingOf("**Blocking**\r\n\r\n" + marker)
		assert.True(t, ok)
		assert.Equal(t, id, got)
	}
	quoting := "```\n" + threadMarkerOf("quoted") + "\n```\n\n" + threadMarkerOf("own")
	got, ok := findingOf(quoting)
	assert.True(t, ok)
	assert.Equal(t, "own", got, "a comment quoting a marker still names its own finding")
	_, ok = findingOf(threadMarkerOf("quoted") + "\n\nand more")
	assert.False(t, ok, "a marker a finding quotes is not its own")
}
