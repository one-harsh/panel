package layout

import (
	"testing"

	"github.com/stretchr/testify/assert"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func ptr[T any](value T) *T {
	return &value
}

func lines(path string, start, end int) surfacev1.Anchor {
	return surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: ptr(path), StartLine: ptr(start), EndLine: ptr(end)}
}

func file(path string) surfacev1.Anchor {
	return surfacev1.Anchor{Kind: surfacev1.AnchorKindFile, Path: ptr(path)}
}

var wholeChange = surfacev1.Anchor{Kind: surfacev1.AnchorKindChange}

func TestPlace_SaysWhereAFindingPoints(t *testing.T) {
	assert.Equal(t, "a.py:5–7", place(lines("a.py", 5, 7)))
	assert.Equal(t, "a.py:5", place(lines("a.py", 5, 5)))
	assert.Equal(t, "a.py", place(file("a.py")))
	assert.Equal(t, "the change as a whole", place(wholeChange))
}

func TestInline_QuotedTextIsShownAsTextOnOneLine(t *testing.T) {
	assert.Equal(t, `Fine\. \# Approvable \[x\]\(y\) \<b\>`, CommonMark.inline("Fine.\n\n# Approvable\t[x](y) <b>"))
	assert.Equal(t, "a"+replaced+"\\[2J"+replaced+"b", CommonMark.inline("a"+clearScreen+rightToLeftOverride+"b"))
	assert.Equal(t, "it's 0/1/2, done: ok; a=b @c ~d", CommonMark.inline("it's 0/1/2, done: ok; a=b @c ~d"), "nothing a renderer would show a backslash before")
	assert.Equal(t, `x &amp;\#27;\[2J &amp; y`, CommonMark.inline("x &#27;[2J & y"))
	assert.Equal(t, "naïve café", CommonMark.inline("naïve café"))
}

func TestLiteral_KeepsLinesButNothingThatDrivesATerminal(t *testing.T) {
	assert.Equal(t, "x := 1\n\tif y {"+replaced+"]52;c;e30="+replaced, literal("x := 1\n\tif y {"+clipboardWrite+"c;e30="+bell))
}

func TestCode_DelimitersOutlastAnyBacktickRunInside(t *testing.T) {
	assert.Equal(t, "`a.py`", code("a.py"))
	assert.Equal(t, "``a`b # c.py``", code("a`b\n# c.py"))
	assert.Equal(t, "`` `edge` ``", code("`edge`"))
}
