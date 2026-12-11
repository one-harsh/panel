package surface

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/one-harsh/panel/internal/review"
)

func TestPlace_SaysWhereAFindingPoints(t *testing.T) {
	assert.Equal(t, "a.py:5–7", Place(review.Anchor{Kind: review.AnchorLines, Path: "a.py", StartLine: 5, EndLine: 7}))
	assert.Equal(t, "a.py:5", Place(review.Anchor{Kind: review.AnchorLines, Path: "a.py", StartLine: 5, EndLine: 5}))
	assert.Equal(t, "a.py", Place(review.Anchor{Kind: review.AnchorFile, Path: "a.py"}))
	assert.Equal(t, "the change as a whole", Place(review.Anchor{Kind: review.AnchorChange}))
}

func TestInline_QuotedTextIsShownAsTextOnOneLine(t *testing.T) {
	assert.Equal(t, `Fine\. \# Approvable \[x\]\(y\) \<b\>`, Inline("Fine.\n\n# Approvable\t[x](y) <b>"))
	assert.Equal(t, "a\ufffd\\[2J\ufffdb", Inline("a\x1b[2J\u202eb"))
	assert.Equal(t, "it's 0/1/2, done: ok; a=b @c ~d", Inline("it's 0/1/2, done: ok; a=b @c ~d"), "nothing a renderer would show a backslash before")
	assert.Equal(t, `x &amp;\#27;\[2J &amp; y`, Inline("x &#27;[2J & y"))
	assert.Equal(t, "naïve café", Inline("naïve café"))
}

func TestLiteral_KeepsLinesButNothingThatDrivesATerminal(t *testing.T) {
	assert.Equal(t, "x := 1\n\tif y {\ufffd]52;c;e30=\ufffd", Literal("x := 1\n\tif y {\x1b]52;c;e30=\x07"))
}

func TestCode_DelimitersOutlastAnyBacktickRunInside(t *testing.T) {
	assert.Equal(t, "`a.py`", Code("a.py"))
	assert.Equal(t, "``a`b # c.py``", Code("a`b\n# c.py"))
	assert.Equal(t, "`` `edge` ``", Code("`edge`"))
}
