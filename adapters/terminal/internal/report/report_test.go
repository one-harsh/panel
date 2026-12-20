package report

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

var laidOut = composed{
	summary: "# Blocked\n\nOne unrounded amount.",
	threads: []thread{
		{severity: surfacev1.FindingSeverityAdvisory, anchor: wholeChange, body: "**Problem.** Y is untested."},
		{severity: surfacev1.FindingSeverityBlocking, anchor: lines("app/orders.py", 2, 3), body: "**Problem.** Not rounded."},
		{anchor: file("app/x.py"), body: "**Problem.** Z is untested."},
	},
}

func TestDocument_TheSummaryThenEachThreadUnderItsPlaceWhatBlocksFirstAndNoneLeftOut(t *testing.T) {
	assert.Equal(t, "# Blocked\n\nOne unrounded amount.\n\n## Blocking (1)\n"+
		"\n### `app/orders.py:2–3`\n\n**Problem.** Not rounded.\n"+
		"\n\n## Advisory (2)\n"+
		"\n### `the change as a whole`\n\n**Problem.** Y is untested.\n"+
		"\n### `app/x.py`\n\n**Problem.** Z is untested.\n\n", document(laidOut, "", true))
	assert.Equal(t, "# Approvable\n", document(composed{summary: "# Approvable"}, "", true))
}

func TestDocument_AGroupWithNoThreadsHasNoHeading(t *testing.T) {
	blocking, advisory := laidOut.threads[1], laidOut.threads[0]

	onlyBlocking := document(composed{summary: "# Blocked", threads: []thread{blocking}}, "", true)
	onlyAdvisory := document(composed{summary: "# Approvable, with advisories", threads: []thread{advisory}}, "", true)

	assert.Equal(t, "# Blocked\n\n## Blocking (1)\n\n### `app/orders.py:2–3`\n\n**Problem.** Not rounded.\n\n", onlyBlocking)
	assert.Equal(t, "# Approvable, with advisories\n\n## Advisory (1)\n\n### `the change as a whole`\n\n**Problem.** Y is untested.\n\n", onlyAdvisory)
}

func TestDocument_NothingInItCanDriveAReadersTerminal(t *testing.T) {
	document := document(composed{summary: "# Blocked\n\nx\x1b[2J \u009b31m\x07 y"}, "", true)

	assert.NotContains(t, document, "\x1b")
	assert.NotContains(t, document, "\x07")
	assert.NotContains(t, document, "\u009b")
}

func TestDocument_AProposalsCodeIsKeptAsWritten(t *testing.T) {
	proposal := "```html\n<p>Fish &#38; chips</p>\n```"

	document := document(composed{summary: "# Blocked", threads: []thread{{anchor: wholeChange, body: proposal}}}, "", true)

	assert.Contains(t, document, proposal)
}

// The details follow the summary, folded away where a Markdown reader can open
// them, and laid out plainly where nothing folds.
func TestDocument_TheDetailsFollowTheSummaryFoldedOrPlain(t *testing.T) {
	report := composed{summary: "# Approvable", details: section{title: "Usage *per* persona", body: "| a |"}}

	assert.Equal(t, "# Approvable\n\n<details>\n<summary>Usage \\*per\\* persona</summary>\n\n| a |\n\n</details>\n", document(report, "", true))
	assert.Equal(t, "# Approvable\n\n## Usage \\*per\\* persona\n\n| a |\n", document(report, "", false))
}

// The operator's line ends the review, after every thread, set apart small
// where a Markdown reader sees it and in italics where nothing is smaller.
func TestDocument_TheTrailerEndsTheReview(t *testing.T) {
	report := composed{
		summary: "# Approvable, with advisories",
		threads: []thread{{severity: surfacev1.FindingSeverityAdvisory, anchor: wholeChange, body: "Z"}},
	}
	trailer := "powered by [GraphN](https://graphn.ai)\x07"

	assert.True(t, strings.HasSuffix(document(report, trailer, true), "Z\n\n<sub>powered by [GraphN](https://graphn.ai)\ufffd</sub>\n"))
	assert.True(t, strings.HasSuffix(document(report, trailer, false), "Z\n\n*powered by [GraphN](https://graphn.ai)\ufffd*\n"))
}

func TestMarkdown_ComposesThePublicationIntoOneDocument(t *testing.T) {
	p := publication()
	p.Trailer = ptr("powered by GLM 5.3")

	assert.Equal(t, document(compose(p), "powered by GLM 5.3", true), Markdown(p, true))
	assert.Equal(t, document(compose(p), "powered by GLM 5.3", false), Markdown(p, false))
}

const wrapAt = 100

func TestTerminal_LaysOutTheSummaryThenEachThreadUnderItsPlace(t *testing.T) {
	report, err := Terminal(publication(), false, wrapAt)
	require.NoError(t, err)

	at := -1
	for _, part := range []string{"Blocked", "One unrounded amount matters most.", "Findings", "Usage per persona", "Blocking (1)", "app/orders.py:2–3", "The amount is not rounded.", "Advisory (1)", "the change as a whole", "Nothing tests Y."} {
		next := strings.Index(report[max(at, 0):], part)
		require.GreaterOrEqual(t, next, 0, part)
		at = max(at, 0) + next
	}
}

func TestTerminal_WrapsAtTheWidthItIsGiven(t *testing.T) {
	for _, width := range []int{40, 72} {
		report, err := Terminal(publication(), false, width)
		require.NoError(t, err)

		widest := 0
		for _, line := range strings.Split(report, "\n") {
			widest = max(widest, utf8.RuneCountInString(strings.TrimRight(line, " ")))
		}
		assert.LessOrEqual(t, widest, width)
		assert.Greater(t, widest, width/2, "the report fills the width it is given")
	}
}

func TestTerminal_AReportThatIsNotForATerminalCarriesNoEscapeCodes(t *testing.T) {
	report, err := Terminal(publication(), false, wrapAt)
	require.NoError(t, err)

	assert.NotContains(t, report, "\x1b[")
}

func TestTerminal_ATerminalReportIsStyled(t *testing.T) {
	report, err := Terminal(publication(), true, wrapAt)
	require.NoError(t, err)

	assert.Contains(t, report, "The amount is not rounded.")
}

func TestTerminal_NothingInAPublicationDrivesTheTerminal(t *testing.T) {
	hostile := publication()
	hostile.Summary = "See below.\x1b[2J\x1b[H\x1b]52;c;cm0gLXJmIH4=\x07\u009b31m"
	hostile.Findings[0].Substance.Problem = "Body\x1b[31m"
	hostile.Findings[1].Substance.Proposal = ptr("x := 1\x1b[31m\x07")
	for _, styled := range []bool{false, true} {
		report, err := Terminal(hostile, styled, wrapAt)
		require.NoError(t, err)

		assert.NotContains(t, report, "\x1b[2J")
		assert.NotContains(t, report, "\x1b]52;")
		assert.NotContains(t, report, "\x07")
		assert.NotContains(t, report, "\u009b")
		if !styled {
			assert.NotContains(t, report, "\x1b", "a report for a file or a log has no escape codes at all")
		}
	}
}

// A proposal's code keeps a numeric reference as written, which a terminal
// renderer would otherwise decode.
func TestTerminal_NoNumericReferenceIsDecodedIntoAControlCharacter(t *testing.T) {
	hostile := publication()
	hostile.Summary = "x &#27;[2J &#x1b;]52;c;e30=&#7; y"
	hostile.Findings[1].Substance.Proposal = ptr("x &#27;[2J &#x1b;]52;c;e30=&#7; y")
	for _, styled := range []bool{false, true} {
		report, err := Terminal(hostile, styled, wrapAt)
		require.NoError(t, err)

		assert.NotContains(t, report, "\x1b[2J")
		assert.NotContains(t, report, "\x1b]52")
		assert.NotContains(t, report, "\x07")
	}
}

// Pins how this renderer treats escapes: a version that showed their
// backslashes fails here rather than in a reader's report.
func TestTerminal_EscapedStructureReadsWithoutBackslashes(t *testing.T) {
	p := publication()
	p.Summary = "Fine. # not a heading [x](y) <b> a_b *c* `d` {e} f|g !h +i -j"

	report, err := Terminal(p, false, wrapAt)
	require.NoError(t, err)

	assert.Contains(t, report, "Fine. # not a heading [x](y) <b> a_b *c* `d` {e} f|g !h +i -j")
}

func TestTerminal_LaysOutTheDetailsPlainly(t *testing.T) {
	p := publication()
	p.Currency = ptr("$")

	report, err := Terminal(p, false, wrapAt)
	require.NoError(t, err)

	assert.Contains(t, report, "Usage per persona")
	assert.Contains(t, report, "$0.012")
	assert.NotContains(t, report, "<details>")
}

func TestTerminal_EndsWithTheTrailer(t *testing.T) {
	p := publication()
	p.Trailer = ptr("powered by GLM 5.3")

	report, err := Terminal(p, false, wrapAt)
	require.NoError(t, err)

	assert.Contains(t, report, "powered by GLM 5.3")
}
