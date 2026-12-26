package adapter

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func onFile(path string) surfacev1.Anchor {
	return surfacev1.Anchor{Kind: surfacev1.AnchorKindFile, Path: &path}
}

var wholeChange = surfacev1.Anchor{Kind: surfacev1.AnchorKindChange}

func TestFileOf_IsTheFindingsOwnOrElseTheFirstForABlockingOne(t *testing.T) {
	files := map[string]gitlab.File{"orders.py": {Path: "orders.py"}, "cart.py": {Path: "cart.py"}}
	for name, tc := range map[string]struct {
		severity surfacev1.FindingSeverity
		anchor   surfacev1.Anchor
		want     string
	}{
		"lines":                              {advisory, onLines("orders.py", 80, 81), "orders.py"},
		"a file":                             {blocking, onFile("orders.py"), "orders.py"},
		"blocking, on an unchanged file":     {blocking, onLines("ledger.py", 2, 3), "cart.py"},
		"blocking, on the change as a whole": {blocking, wholeChange, "cart.py"},
		"advisory, on an unchanged file":     {advisory, onFile("ledger.py"), ""},
		"advisory, on the change as a whole": {advisory, wholeChange, ""},
	} {
		t.Run(name, func(t *testing.T) {
			got, found := fileOf(finding("f", tc.severity, tc.anchor), files)
			assert.Equal(t, tc.want, got.Path)
			assert.Equal(t, tc.want != "", found)
		})
	}
	_, found := fileOf(finding("f", blocking, wholeChange), nil)
	assert.False(t, found, "a diff with no file has no place")

	withdrawn := "gone"
	for severity, threaded := range map[surfacev1.FindingSeverity]bool{blocking: true, advisory: false} {
		remains := finding("f", severity, onFile("orders.py"))
		remains.RemainsOf = &withdrawn
		_, found := fileOf(remains, files)
		assert.Equal(t, threaded, found, severity)
	}
}

func TestWhereabouts_AreSaidUnlessTheThreadIsOnTheFileItIsAbout(t *testing.T) {
	orders := gitlab.File{Path: "orders.py"}
	assert.Empty(t, whereabouts(onFile("orders.py"), orders, ""))
	assert.Equal(t, "**About** [`orders.py:4–6`](https://x).\n\n", whereabouts(onLines("orders.py", 4, 6), orders, "https://x"))
	assert.Equal(t, "**About** ``a`.py``.\n\n", whereabouts(onFile("a`.py"), orders, ""))
	assert.Equal(t, "**About the change as a whole.**\n\n", whereabouts(wholeChange, orders, ""))
}
