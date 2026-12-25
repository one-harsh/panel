package report

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func TestMarkdown_IsTheSharedLayoutEscapedAsPlainMarkdown(t *testing.T) {
	p := publication()
	p.Trailer = ptr("powered by GLM 5.3")
	profile := layout.CommonMark.On(layout.Host{Reviewed: reviewed})

	assert.Equal(t, layout.Markdown(p, profile, true), Layout{}.Markdown(p, reviewed, true))
	assert.Equal(t, layout.Markdown(p, profile, false), Layout{}.Markdown(p, reviewed, false))
}

const (
	wrapAt   = 100
	reviewed = surfacev1.Revision("7e1d0000000000000000000000000000000000cc")
)

func TestTerminal_LaysOutTheSummaryThenEachThreadUnderItsPlace(t *testing.T) {
	report, err := Layout{}.Terminal(publication(), reviewed, false, false, wrapAt)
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
		report, err := Layout{}.Terminal(publication(), reviewed, false, false, width)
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
	report, err := Layout{}.Terminal(publication(), reviewed, false, false, wrapAt)
	require.NoError(t, err)

	assert.NotContains(t, report, controlSequence)
}

func TestTerminal_ATerminalReportIsStyledForItsBackground(t *testing.T) {
	dark, err := Layout{}.Terminal(publication(), reviewed, true, true, wrapAt)
	require.NoError(t, err)
	light, err := Layout{}.Terminal(publication(), reviewed, true, false, wrapAt)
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
		report, err := Layout{}.Terminal(hostile, reviewed, styled, true, wrapAt)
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

// Code, in a line or a block, keeps a numeric reference as written, which a terminal
// renderer would otherwise decode.
func TestTerminal_NoNumericReferenceIsDecodedIntoAControlCharacter(t *testing.T) {
	hostile := publication()
	hostile.Summary = "x &#27;[2J &#x1b;]52;c;e30=&#7; y"
	hostile.Findings[1].Substance.Remedy = "x `&#27;[2J &#x1b;]52;c;e30=&#7;` y"
	hostile.Findings[1].Substance.Proposal = ptr("x\n&#27;[2J &#x1b;]52;c;e30=&#7; y")
	for _, styled := range []bool{false, true} {
		report, err := Layout{}.Terminal(hostile, reviewed, styled, true, wrapAt)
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
	p.Summary = "Fine. # not a heading [x](y) <b> a_b *c* d` {e} f|g !h +i -j"

	report, err := Layout{}.Terminal(p, reviewed, false, false, wrapAt)
	require.NoError(t, err)

	assert.Contains(t, report, "Fine. # not a heading [x](y) <b> a_b *c* d` {e} f|g !h +i -j")
}

func TestTerminal_LaysOutTheDetailsPlainly(t *testing.T) {
	p := publication()
	p.Currency = ptr("$")

	report, err := Layout{}.Terminal(p, reviewed, false, false, wrapAt)
	require.NoError(t, err)

	assert.Contains(t, report, "Usage per persona")
	assert.Contains(t, report, "$0.012")
	assert.NotContains(t, report, "<details>")
}

func TestTerminal_EndsWithTheTrailer(t *testing.T) {
	p := publication()
	p.Trailer = ptr("powered by GLM 5.3")

	report, err := Layout{}.Terminal(p, reviewed, false, false, wrapAt)
	require.NoError(t, err)

	assert.Contains(t, report, "powered by GLM 5.3")
}

// Nothing folds at a terminal, so the closed findings are laid out under
// their count; the Markdown report folds them away under it.
func TestTerminal_LaysOutTheClosedFindingsUnderTheirCount(t *testing.T) {
	p := publication()
	p.Closed = []surfacev1.ClosedFinding{{ID: "41ab000-p1-tests-1", Anchor: wholeChange, Problem: "Rounding is not tested.",
		Cause: surfacev1.ClosedFindingCauseFixed, At: ptr(reviewed)}}

	report, err := Layout{}.Terminal(p, reviewed, false, false, wrapAt)
	require.NoError(t, err)

	at := -1
	for _, part := range []string{"Findings", "1 earlier finding closed", "the change as a whole · Fixed, at 7e1d000: Rounding is not tested.", "Usage per persona", "Blocking (1)"} {
		next := strings.Index(report[max(at, 0):], part)
		require.GreaterOrEqual(t, next, 0, part)
		at = max(at, 0) + next
	}
	assert.Contains(t, Layout{}.Markdown(p, reviewed, true), "<details>\n<summary>1 earlier finding closed</summary>\n\n- `the change as a whole` · Fixed, at `7e1d000`: Rounding is not tested\\.\n\n</details>")
}
