package adapter

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func onFile(path string) surfacev1.Anchor {
	return surfacev1.Anchor{Kind: surfacev1.AnchorKindFile, Path: &path}
}

func onLines(path string, start, end int) surfacev1.Anchor {
	return surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: &path, StartLine: &start, EndLine: &end}
}

func TestSpotOf_WhatRemainsOfAWithdrawnFindingGetsAThreadOnlyWhenItBlocks(t *testing.T) {
	withdrawn := "gone"
	diff := map[string][]github.Lines{"orders.py": {{Start: 10, End: 20}}}
	for severity, placed := range map[surfacev1.FindingSeverity]bool{surfacev1.FindingSeverityBlocking: true, surfacev1.FindingSeverityAdvisory: false} {
		_, ok := spotOf(surfacev1.Finding{Severity: severity, Anchor: onLines("orders.py", 12, 14), RemainsOf: &withdrawn}, diff, layout.Host{})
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
				got, ok := spotOf(surfacev1.Finding{Severity: severity, Anchor: tc.anchor}, diff, layout.Host{})
				assert.Equal(t, placed, ok, severity)
				if placed {
					assert.Equal(t, tc.want, got, severity)
				}
			}
			_, ok := spotOf(surfacev1.Finding{Severity: surfacev1.FindingSeverityBlocking, Anchor: tc.anchor}, nil, layout.Host{})
			assert.False(t, ok, "a diff with no line to comment on")
		})
	}
}

func TestSpotOf_AFindingPinnedToAnEarlierHeadHasNoLineOfItsOwn(t *testing.T) {
	diff := map[string][]github.Lines{"orders.py": {{Start: 10, End: 20}}}
	earlier := surfacev1.Revision("41ab")
	for severity, placed := range map[surfacev1.FindingSeverity]bool{surfacev1.FindingSeverityBlocking: true, surfacev1.FindingSeverityAdvisory: false} {
		got, ok := spotOf(surfacev1.Finding{Severity: severity, Anchor: onLines("orders.py", 12, 14), PlacedAt: &earlier}, diff, layout.Host{Reviewed: "9f2c"})

		assert.Equal(t, placed, ok, severity)
		if placed {
			assert.Equal(t, spot{path: "orders.py", lines: github.Lines{Start: 10, End: 10}}, got, "it goes on the diff's first line")
		}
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

func TestCommentOnRisk_SaysWhenItsLinesWereRemoved(t *testing.T) {
	id, anchor := "r1", onFile("a.py")

	comment := commentOnRisk(surfacev1.Risk{ID: &id, Anchor: &anchor, Reason: "Drops totals"}, nil, spot{path: "a.py", lines: github.Lines{Start: 1, End: 1}},
		layout.Host{LinkTo: func(surfacev1.Anchor, surfacev1.Revision) string { return "" }})

	assert.True(t, strings.HasPrefix(comment.Body, "**About lines this change removes from the file.**\n\n**Risk for a person to weigh**"), comment.Body)
}

func TestLinkTo_KeepsEveryCharacterOfAPathInsideTheAddress(t *testing.T) {
	const web = "https://github.com/acme/shop"

	assert.Equal(t, web+"/blob/9f2c/app/orders.py#L4-L6", linkTo(web, "9f2c", onLines("app/orders.py", 4, 6)))
	assert.Equal(t, web+"/blob/9f2c/a%20%28b%29%3Fc%23d%5D/%3Ci%3E.py#L4", linkTo(web, "9f2c", onLines("a (b)?c#d]/<i>.py", 4, 4)))
	assert.Equal(t, web+"/blob/9f2c/README.md?plain=1#L4", linkTo(web, "9f2c", onLines("README.md", 4, 4)))
	assert.Empty(t, linkTo(web, "9f2c", surfacev1.Anchor{Kind: surfacev1.AnchorKindChange}))
}
