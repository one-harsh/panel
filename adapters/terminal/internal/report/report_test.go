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
	document := document(composed{summary: "# Blocked\n\nx" + clearScreen + " " + controlSequenceByte + "31m" + bell + " y"}, "", true)

	assert.NotContains(t, document, escape)
	assert.NotContains(t, document, bell)
	assert.NotContains(t, document, controlSequenceByte)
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
	trailer := "powered by [GraphN](https://graphn.ai)" + bell

	assert.True(t, strings.HasSuffix(document(report, trailer, true), "Z\n\n<sub>powered by [GraphN](https://graphn.ai)"+replaced+"</sub>\n"))
	assert.True(t, strings.HasSuffix(document(report, trailer, false), "Z\n\n*powered by [GraphN](https://graphn.ai)"+replaced+"*\n"))
}

func TestMarkdown_ComposesThePublicationIntoOneDocument(t *testing.T) {
	p := publication()
	p.Trailer = ptr("powered by GLM 5.3")

	assert.Equal(t, document(compose(p), "powered by GLM 5.3", true), Layout{}.Markdown(p, true))
	assert.Equal(t, document(compose(p), "powered by GLM 5.3", false), Layout{}.Markdown(p, false))
}

const wrapAt = 100

func TestTerminal_LaysOutTheSummaryThenEachThreadUnderItsPlace(t *testing.T) {
	report, err := Layout{}.Terminal(publication(), false, false, wrapAt)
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
		report, err := Layout{}.Terminal(publication(), false, false, width)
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
	report, err := Layout{}.Terminal(publication(), false, false, wrapAt)
	require.NoError(t, err)

	assert.NotContains(t, report, controlSequence)
}

func TestTerminal_ATerminalReportIsStyledForItsBackground(t *testing.T) {
	dark, err := Layout{}.Terminal(publication(), true, true, wrapAt)
	require.NoError(t, err)
	light, err := Layout{}.Terminal(publication(), true, false, wrapAt)
	require.NoError(t, err)

	for _, report := range []string{dark, light} {
		assert.Contains(t, report, controlSequence, "styled, the report carries a terminal's styling")
		assert.Contains(t, stripped(report), "The amount is not rounded.")
	}
	assert.NotEqual(t, dark, light, "a dark terminal and a light one are styled apart")
	assert.Equal(t, stripped(dark), stripped(light), "the same report on either")
}

func TestTerminal_NothingInAPublicationDrivesTheTerminal(t *testing.T) {
	hostile := publication()
	hostile.Summary = "See below." + clearScreen + cursorHome + clipboardAttack + controlSequenceByte + "31m"
	hostile.Findings[0].Substance.Problem = "Body" + red
	hostile.Findings[1].Substance.Proposal = ptr("x := 1" + red + bell)
	for _, styled := range []bool{false, true} {
		report, err := Layout{}.Terminal(hostile, styled, true, wrapAt)
		require.NoError(t, err)

		assert.NotContains(t, report, clearScreen)
		assert.NotContains(t, report, clipboardWrite)
		assert.NotContains(t, report, bell)
		assert.NotContains(t, report, controlSequenceByte)
		if !styled {
			assert.NotContains(t, report, escape, "a report for a file or a log has no escape codes at all")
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
		report, err := Layout{}.Terminal(hostile, styled, true, wrapAt)
		require.NoError(t, err)

		assert.NotContains(t, report, clearScreen)
		assert.NotContains(t, report, clipboardWrite)
		assert.NotContains(t, report, bell)
	}
}

// Pins how this renderer treats escapes: a version that showed their
// backslashes fails here rather than in a reader's report.
func TestTerminal_EscapedStructureReadsWithoutBackslashes(t *testing.T) {
	p := publication()
	p.Summary = "Fine. # not a heading [x](y) <b> a_b *c* `d` {e} f|g !h +i -j"

	report, err := Layout{}.Terminal(p, false, false, wrapAt)
	require.NoError(t, err)

	assert.Contains(t, report, "Fine. # not a heading [x](y) <b> a_b *c* `d` {e} f|g !h +i -j")
}

func TestTerminal_LaysOutTheDetailsPlainly(t *testing.T) {
	p := publication()
	p.Currency = ptr("$")

	report, err := Layout{}.Terminal(p, false, false, wrapAt)
	require.NoError(t, err)

	assert.Contains(t, report, "Usage per persona")
	assert.Contains(t, report, "$0.012")
	assert.NotContains(t, report, "<details>")
}

func TestTerminal_EndsWithTheTrailer(t *testing.T) {
	p := publication()
	p.Trailer = ptr("powered by GLM 5.3")

	report, err := Layout{}.Terminal(p, false, false, wrapAt)
	require.NoError(t, err)

	assert.Contains(t, report, "powered by GLM 5.3")
}
