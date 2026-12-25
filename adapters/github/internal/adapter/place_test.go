package adapter

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func onFile(path string) surfacev1.Anchor {
	return surfacev1.Anchor{Kind: surfacev1.AnchorKindFile, Path: &path}
}

func onLines(path string, start, end int) surfacev1.Anchor {
	return surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: &path, StartLine: &start, EndLine: &end}
}

func TestNearest_IsWhatTheFirstBlockTouchedHoldsOrElseTheNearestLineShown(t *testing.T) {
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
			assert.Equal(t, tc.want, nearest(onLines("orders.py", tc.start, tc.end), blocks))
		})
	}
}

func TestSpotOf_WhatRemainsOfAWithdrawnFindingGetsAThreadOnlyWhenItBlocks(t *testing.T) {
	withdrawn := "gone"
	diff := map[string][]github.Lines{"orders.py": {{Start: 10, End: 20}}}
	for severity, placed := range map[surfacev1.FindingSeverity]bool{surfacev1.FindingSeverityBlocking: true, surfacev1.FindingSeverityAdvisory: false} {
		_, ok := spotOf(surfacev1.Finding{Severity: severity, Anchor: onLines("orders.py", 12, 14), RemainsOf: &withdrawn}, diff)
		assert.Equal(t, placed, ok, severity)
	}
}

func TestSpotOf_AFindingWithNoLineOfItsOwnGetsAThreadOnlyIfItBlocks(t *testing.T) {
	diff := map[string][]github.Lines{"orders.py": {{Start: 10, End: 20}, {Start: 40, End: 50}}, "ledger.py": {{Start: 5, End: 9}}}
	onDiff := spot{path: "ledger.py", lines: github.Lines{Start: 5, End: 5}}
	for name, tc := range map[string]struct {
		anchor surfacev1.Anchor
		own    bool
		want   spot
	}{
		"lines in the diff":   {onLines("orders.py", 12, 14), true, spot{path: "orders.py", lines: github.Lines{Start: 12, End: 14}}},
		"a file in the diff":  {onFile("orders.py"), true, spot{path: "orders.py", lines: github.Lines{Start: 10, End: 10}}},
		"lines outside it":    {onLines("tax.py", 1, 2), false, onDiff},
		"a file outside it":   {onFile("tax.py"), false, onDiff},
		"the change as whole": {surfacev1.Anchor{Kind: surfacev1.AnchorKindChange}, false, onDiff},
	} {
		t.Run(name, func(t *testing.T) {
			for severity, placed := range map[surfacev1.FindingSeverity]bool{surfacev1.FindingSeverityBlocking: true, surfacev1.FindingSeverityAdvisory: tc.own} {
				got, ok := spotOf(surfacev1.Finding{Severity: severity, Anchor: tc.anchor}, diff)
				assert.Equal(t, placed, ok, severity)
				if placed {
					assert.Equal(t, tc.want, got, severity)
				}
			}
			_, ok := spotOf(surfacev1.Finding{Severity: surfacev1.FindingSeverityBlocking, Anchor: tc.anchor}, nil)
			assert.False(t, ok, "a diff with no line to comment on")
		})
	}
}

func TestWhereabouts_AreSaidOnlyWhereTheCommentIsNotOnAllTheFindingIsAbout(t *testing.T) {
	on := func(start, end int) spot { return spot{path: "a.py", lines: github.Lines{Start: start, End: end}} }
	assert.Empty(t, whereabouts(onLines("a.py", 4, 6), on(4, 6), "https://x"))
	assert.Equal(t, "**About lines 4–60**, only partly in this block of the diff:\n\nhttps://x\n\n",
		whereabouts(onLines("a.py", 4, 60), on(4, 9), "https://x"))
	assert.Equal(t, "**About line 80**, which this diff does not show:\n\nhttps://x\n\n",
		whereabouts(onLines("a.py", 80, 80), on(9, 9), "https://x"))
	assert.Equal(t, "**About the whole file.**\n\n", whereabouts(onFile("a.py"), on(1, 1), ""))
	assert.Equal(t, "**About the change as a whole.**\n\n", whereabouts(surfacev1.Anchor{Kind: surfacev1.AnchorKindChange}, on(1, 1), ""))
	assert.Equal(t, "**About** `b.py:4–6`, which has no line in this diff to comment on.\n\nhttps://x\n\n",
		whereabouts(onLines("b.py", 4, 6), on(1, 1), "https://x"))
	assert.Equal(t, "**About** ``b`.py``, which has no line in this diff to comment on.\n\n", whereabouts(onFile("b`.py"), on(1, 1), ""))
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
