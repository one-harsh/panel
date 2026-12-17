package terminal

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
	Summary: "# Blocked\n\nOne unrounded amount.\n\n## Findings\n\n- **Blocking** · `app/orders.py:2–3`: The amount is not rounded.",
	Threads: []surface.Thread{
		{Finding: "p1-correctness-1", Severity: review.SeverityBlocking, Anchor: review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 2, EndLine: 3}, Body: "**Problem.** The amount is not rounded."},
		{Finding: "p2-tests-1", Severity: review.SeverityAdvisory, Anchor: review.Anchor{Kind: review.AnchorChange}, Body: "**Problem.** Nothing tests Y."},
	},
}

func TestPublish_LaysOutTheSummaryThenEachThreadUnderItsPlace(t *testing.T) {
	var out bytes.Buffer

	require.NoError(t, New(&out, false).Publish(t.Context(), publication))

	report := out.String()
	at := -1
	for _, part := range []string{"Blocked", "One unrounded amount.", "Findings", "Blocking (1)", "app/orders.py:2–3", "The amount is not rounded.", "Advisory (1)", "the change as a whole", "Nothing tests Y."} {
		next := strings.Index(report[max(at, 0):], part)
		require.GreaterOrEqual(t, next, 0, part)
		at = max(at, 0) + next
	}
}

func TestPublish_AReportThatIsNotForATerminalCarriesNoEscapeCodes(t *testing.T) {
	var out bytes.Buffer

	require.NoError(t, New(&out, false).Publish(t.Context(), publication))

	assert.NotContains(t, out.String(), "\x1b[")
}

func TestPublish_ATerminalReportIsStyled(t *testing.T) {
	var out bytes.Buffer

	require.NoError(t, New(&out, true).Publish(t.Context(), publication))

	assert.Contains(t, out.String(), "The amount is not rounded.")
}

func TestPublish_AWriterThatFailsIsAnError(t *testing.T) {
	closed, err := os.CreateTemp(t.TempDir(), "report")
	require.NoError(t, err)
	require.NoError(t, closed.Close())

	err = New(closed, false).Publish(t.Context(), publication)

	assert.ErrorIs(t, err, os.ErrClosed)
}

func TestCapabilities_ATerminalSupportsNoneOfAHostsActions(t *testing.T) {
	assert.Equal(t, surface.Capabilities{}, New(&bytes.Buffer{}, false).Capabilities())
}

func TestPublish_NothingInAPublicationDrivesTheTerminal(t *testing.T) {
	hostile := surface.Publication{
		Summary: "# Blocked\n\nSee below.\x1b[2J\x1b[H\x1b]52;c;cm0gLXJmIH4=\x07\u009b31m",
		Threads: []surface.Thread{{Anchor: review.Anchor{Kind: review.AnchorChange}, Body: "Body\x1b[31m"}},
	}
	for _, styled := range []bool{false, true} {
		var out bytes.Buffer

		require.NoError(t, New(&out, styled).Publish(t.Context(), hostile))

		report := out.String()
		assert.NotContains(t, report, "\x1b[2J")
		assert.NotContains(t, report, "\x1b]52;")
		assert.NotContains(t, report, "\x07")
		assert.NotContains(t, report, "\u009b")
		if !styled {
			assert.NotContains(t, report, "\x1b", "a report for a file or a log has no escape codes at all")
		}
	}
}

func TestPublish_NoNumericReferenceIsDecodedIntoAControlCharacter(t *testing.T) {
	hostile := surface.Publication{Summary: "# Blocked\n\nx &#27;[2J &#x1b;]52;c;e30=&#7; y"}
	for _, styled := range []bool{false, true} {
		var out bytes.Buffer

		require.NoError(t, New(&out, styled).Publish(t.Context(), hostile))

		assert.NotContains(t, out.String(), "\x1b[2J")
		assert.NotContains(t, out.String(), "\x1b]52")
		assert.NotContains(t, out.String(), "\x07")
	}
}

// Pins how this renderer treats escapes: a version that showed their
// backslashes fails here rather than in a reader's report.
func TestPublish_EscapedStructureReadsWithoutBackslashes(t *testing.T) {
	var out bytes.Buffer

	require.NoError(t, New(&out, false).Publish(t.Context(), surface.Publication{
		Summary: "# Blocked\n\nFine\\. \\# not a heading \\[x\\]\\(y\\) \\<b\\> a\\_b \\*c\\* \\`d\\` \\{e\\} f\\|g \\!h \\+i \\-j",
	}))

	assert.Contains(t, out.String(), "Fine. # not a heading [x](y) <b> a_b *c* `d` {e} f|g !h +i -j")
}

func TestPublish_LaysOutTheDetailsPlainly(t *testing.T) {
	var out bytes.Buffer
	publication := surface.Publication{Summary: "# Approvable", Details: surface.Section{Title: "Usage per persona", Body: "| Persona | Cost |\n|---|---:|\n| Scout | $0.059 |"}}

	require.NoError(t, New(&out, false).Publish(t.Context(), publication))

	assert.Contains(t, out.String(), "Usage per persona")
	assert.Contains(t, out.String(), "$0.059")
	assert.NotContains(t, out.String(), "<details>")
}

func TestPublish_EndsWithTheTrailer(t *testing.T) {
	var out bytes.Buffer

	require.NoError(t, New(&out, false).Publish(t.Context(), surface.Publication{Summary: "# Approvable", Trailer: "powered by GLM 5.3"}))

	assert.Contains(t, out.String(), "powered by GLM 5.3")
}
