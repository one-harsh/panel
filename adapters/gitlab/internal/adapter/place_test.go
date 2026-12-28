package adapter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	"github.com/one-harsh/panel/adapters/internal/layout"
	"github.com/one-harsh/panel/adapters/internal/lines"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func onFile(path string) surfacev1.Anchor {
	return surfacev1.Anchor{Kind: surfacev1.AnchorKindFile, Path: &path}
}

var wholeChange = surfacev1.Anchor{Kind: surfacev1.AnchorKindChange}

func TestSpotOf_IsTheFindingsLinesOrItsFileOrElseAnotherLineForABlockingOne(t *testing.T) {
	orders, logo := gitlab.File{Path: "orders.py", Blocks: []lines.Range{{Start: 3, End: 9}}}, gitlab.File{Path: "logo.png"}
	files := map[string]gitlab.File{"orders.py": orders, "logo.png": logo}
	on := func(file gitlab.File, start, end int) *gitlab.Spot {
		return &gitlab.Spot{File: file, Lines: lines.Range{Start: start, End: end}}
	}
	for name, tc := range map[string]struct {
		severity surfacev1.FindingSeverity
		anchor   surfacev1.Anchor
		want     *gitlab.Spot
	}{
		"lines the diff shows":               {advisory, onLines("orders.py", 4, 6), on(orders, 4, 6)},
		"lines it does not":                  {advisory, onLines("orders.py", 80, 81), on(orders, 9, 9)},
		"lines of a file shown without any":  {blocking, onLines("logo.png", 1, 1), on(logo, 0, 0)},
		"a file":                             {blocking, onFile("orders.py"), on(orders, 0, 0)},
		"blocking, on an unchanged file":     {blocking, onLines("ledger.py", 2, 3), on(orders, 3, 3)},
		"blocking, on the change as a whole": {blocking, wholeChange, on(orders, 3, 3)},
		"advisory, on an unchanged file":     {advisory, onFile("ledger.py"), nil},
		"advisory, on the change as a whole": {advisory, wholeChange, nil},
	} {
		t.Run(name, func(t *testing.T) {
			got, found := spotOf(finding("f", tc.severity, tc.anchor), files, layout.Host{})
			require.Equal(t, tc.want != nil, found)
			if found {
				assert.Equal(t, *tc.want, got)
			}
		})
	}
	got, found := spotOf(finding("f", blocking, wholeChange), map[string]gitlab.File{"logo.png": logo}, layout.Host{})
	assert.True(t, found)
	assert.Equal(t, gitlab.Spot{File: logo}, got, "a diff that shows no line still has a file")
	_, found = spotOf(finding("f", blocking, wholeChange), nil, layout.Host{})
	assert.False(t, found, "a diff with no file has no place")

	withdrawn := "gone"
	for severity, threaded := range map[surfacev1.FindingSeverity]bool{blocking: true, advisory: false} {
		remains := finding("f", severity, onFile("orders.py"))
		remains.RemainsOf = &withdrawn
		_, found := spotOf(remains, files, layout.Host{})
		assert.Equal(t, threaded, found, severity)
	}
}

func TestWhereabouts_AreSaidUnlessTheThreadIsOnExactlyWhatItIsAbout(t *testing.T) {
	on := func(start, end int) gitlab.Spot {
		return gitlab.Spot{File: gitlab.File{Path: "orders.py"}, Lines: lines.Range{Start: start, End: end}}
	}
	assert.Empty(t, whereabouts(onLines("orders.py", 4, 6), on(4, 6), "https://x"))
	assert.Empty(t, whereabouts(onFile("orders.py"), on(0, 0), ""))
	assert.Equal(t, "**About** [`orders.py:4–60`](https://x).\n\n", whereabouts(onLines("orders.py", 4, 60), on(4, 9), "https://x"))
	assert.Equal(t, "**About** [`orders.py:4`](https://x).\n\n", whereabouts(onLines("orders.py", 4, 4), on(0, 0), "https://x"))
	assert.Equal(t, "**About** [`ledger.py:4`](https://x).\n\n", whereabouts(onLines("ledger.py", 4, 4), on(4, 4), "https://x"))
	assert.Equal(t, "**About** ``a`.py``.\n\n", whereabouts(onFile("a`.py"), on(3, 3), ""))
	assert.Equal(t, "**About the change as a whole.**\n\n", whereabouts(wholeChange, on(3, 3), ""))
}

func TestSpotOf_AFindingPinnedToAnEarlierHeadHasNoLineOfItsOwn(t *testing.T) {
	orders := gitlab.File{Path: "orders.py", Blocks: []lines.Range{{Start: 3, End: 9}}}
	earlier := surfacev1.Revision("41ab")
	for severity, want := range map[surfacev1.FindingSeverity]*gitlab.Spot{
		blocking: {File: orders, Lines: lines.Range{Start: 3, End: 3}},
		advisory: nil,
	} {
		pinned := finding("f", severity, onLines("orders.py", 4, 6))
		pinned.PlacedAt = &earlier

		got, found := spotOf(pinned, map[string]gitlab.File{"orders.py": orders}, layout.Host{Reviewed: "9f2c"})

		require.Equal(t, want != nil, found, severity)
		if found {
			assert.Equal(t, *want, got, "it goes on the diff's first line, which first says what it is about")
		}
	}
}

func TestSpotOfRisk_IsItsLinesOrItsFileOrElseTheFirstLine(t *testing.T) {
	orders := gitlab.File{Path: "orders.py", Blocks: []lines.Range{{Start: 3, End: 9}}}
	files := map[string]gitlab.File{"orders.py": orders}
	for name, tc := range map[string]struct {
		anchor surfacev1.Anchor
		want   gitlab.Spot
	}{
		"its lines":         {onLines("orders.py", 4, 6), gitlab.Spot{File: orders, Lines: lines.Range{Start: 4, End: 6}}},
		"its file":          {onFile("orders.py"), gitlab.Spot{File: orders}},
		"an unchanged file": {onLines("ledger.py", 2, 3), gitlab.Spot{File: orders, Lines: lines.Range{Start: 3, End: 3}}},
	} {
		got, found := spotOfRisk(tc.anchor, files)
		assert.True(t, found, name)
		assert.Equal(t, tc.want, got, name)
	}
	_, found := spotOfRisk(onFile("orders.py"), nil)
	assert.False(t, found, "a diff with no file has no place")
}

func TestRiskThreadOf_SaysWhenItsLinesWereRemoved(t *testing.T) {
	id, anchor := "r1", onFile("orders.py")
	host := layout.Host{LinkTo: func(surfacev1.Anchor, surfacev1.Revision) string { return "" }}

	said := riskThreadOf(surfacev1.Risk{ID: &id, Anchor: &anchor, Reason: "Drops totals"}, nil, gitlab.Spot{File: gitlab.File{Path: "orders.py"}}, host)

	assert.Equal(t, "**About lines this change removes from the file.**\n\n**Risk for a person to weigh**\n\nDrops totals", said)
}
