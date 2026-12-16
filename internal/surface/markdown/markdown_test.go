package markdown

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/surface"
)

var publication = surface.Publication{
	Summary: "# Blocked\n\nOne unrounded amount.",
	Threads: []surface.Thread{
		{Finding: "p2-tests-1", Severity: review.SeverityAdvisory, Anchor: review.Anchor{Kind: review.AnchorChange}, Body: "**Problem.** Y is untested."},
		{Finding: "p1-correctness-1", Severity: review.SeverityBlocking, Anchor: review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 2, EndLine: 3}, Body: "**Problem.** Not rounded."},
		{Finding: "p3-tests-1", Anchor: review.Anchor{Kind: review.AnchorFile, Path: "app/x.py"}, Body: "**Problem.** Z is untested."},
	},
}

func TestDocument_TheSummaryThenEachThreadUnderItsPlaceWhatBlocksFirstAndNoneLeftOut(t *testing.T) {
	assert.Equal(t, "# Blocked\n\nOne unrounded amount.\n\n## Blocking (1)\n"+
		"\n### `app/orders.py:2–3`\n\n**Problem.** Not rounded.\n"+
		"\n\n## Advisory (2)\n"+
		"\n### `the change as a whole`\n\n**Problem.** Y is untested.\n"+
		"\n### `app/x.py`\n\n**Problem.** Z is untested.\n\n", Document(publication, true))
	assert.Equal(t, "# Approvable\n", Document(surface.Publication{Summary: "# Approvable"}, true))
}

func TestDocument_AGroupWithNoThreadsHasNoHeading(t *testing.T) {
	blocking, advisory := publication.Threads[1], publication.Threads[0]

	onlyBlocking := Document(surface.Publication{Summary: "# Blocked", Threads: []surface.Thread{blocking}}, true)
	onlyAdvisory := Document(surface.Publication{Summary: "# Approvable, with advisories", Threads: []surface.Thread{advisory}}, true)

	assert.Equal(t, "# Blocked\n\n## Blocking (1)\n\n### `app/orders.py:2–3`\n\n**Problem.** Not rounded.\n\n", onlyBlocking)
	assert.Equal(t, "# Approvable, with advisories\n\n## Advisory (1)\n\n### `the change as a whole`\n\n**Problem.** Y is untested.\n\n", onlyAdvisory)
}

func TestDocument_NothingInItCanDriveAReadersTerminal(t *testing.T) {
	document := Document(surface.Publication{Summary: "# Blocked\n\nx\x1b[2J \u009b31m\x07 y"}, true)

	assert.NotContains(t, document, "\x1b")
	assert.NotContains(t, document, "\x07")
	assert.NotContains(t, document, "\u009b")
}

func TestDocument_AProposalsCodeIsKeptAsWritten(t *testing.T) {
	proposal := "```html\n<p>Fish &#38; chips</p>\n```"

	document := Document(surface.Publication{Summary: "# Blocked", Threads: []surface.Thread{{Anchor: review.Anchor{Kind: review.AnchorChange}, Body: proposal}}}, true)

	assert.Contains(t, document, proposal)
}

func TestPublish_WritesTheDocument(t *testing.T) {
	var out bytes.Buffer

	require.NoError(t, New(&out).Publish(t.Context(), publication))

	assert.Equal(t, Document(publication, true), out.String())
	assert.Equal(t, surface.Capabilities{}, New(&out).Capabilities())
}

func TestPublish_AWriterThatFailsIsAnError(t *testing.T) {
	closed, err := os.CreateTemp(t.TempDir(), "report")
	require.NoError(t, err)
	require.NoError(t, closed.Close())

	assert.ErrorIs(t, New(closed).Publish(t.Context(), publication), os.ErrClosed)
}

// The details follow the summary, folded away where a Markdown reader can open
// them, and laid out plainly where nothing folds.
func TestDocument_TheDetailsFollowTheSummaryFoldedOrPlain(t *testing.T) {
	publication := surface.Publication{Summary: "# Approvable", Details: surface.Section{Title: "Usage *per* persona", Body: "| a |"}}

	assert.Equal(t, "# Approvable\n\n<details>\n<summary>Usage \\*per\\* persona</summary>\n\n| a |\n\n</details>\n", Document(publication, true))
	assert.Equal(t, "# Approvable\n\n## Usage \\*per\\* persona\n\n| a |\n", Document(publication, false))
}

// The operator's line ends the review, after every thread, set apart small
// where a Markdown reader sees it and in italics where nothing is smaller.
func TestDocument_TheTrailerEndsTheReview(t *testing.T) {
	publication := surface.Publication{
		Summary: "# Approvable, with advisories",
		Threads: []surface.Thread{{Severity: review.SeverityAdvisory, Anchor: review.Anchor{Kind: review.AnchorChange}, Body: "Z"}},
		Trailer: "powered by [GraphN](https://graphn.ai)\x07",
	}

	assert.True(t, strings.HasSuffix(Document(publication, true), "Z\n\n<sub>powered by [GraphN](https://graphn.ai)\ufffd</sub>\n"))
	assert.True(t, strings.HasSuffix(Document(publication, false), "Z\n\n*powered by [GraphN](https://graphn.ai)\ufffd*\n"))
}
