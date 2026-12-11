package surface

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/one-harsh/panel/internal/review"
)

type Capabilities struct {
	InlineComments    bool
	Threads           bool
	Resolving         bool
	Approving         bool
	RequestingChanges bool
	Checks            bool
}

type Thread struct {
	Finding review.FindingID
	Anchor  review.Anchor
	Body    string
}

type Publication struct {
	Summary string
	Threads []Thread
}

type Surface interface {
	Capabilities() Capabilities
	Publish(ctx context.Context, publication Publication) error
}

// Where a finding points, said the same way by the Herald's summary and by
// every surface that lays out its thread.
func Place(anchor review.Anchor) string {
	switch {
	case anchor.Kind == review.AnchorLines && anchor.StartLine == anchor.EndLine:
		return fmt.Sprintf("%s:%d", anchor.Path, anchor.StartLine)
	case anchor.Kind == review.AnchorLines:
		return fmt.Sprintf("%s:%d–%d", anchor.Path, anchor.StartLine, anchor.EndLine)
	case anchor.Kind == review.AnchorFile:
		return anchor.Path
	}
	return "the change as a whole"
}

// Text a review quotes, whether a model wrote it or a file holds it, is shown
// as text: nothing in it can start a heading, a list, a link or markup, break
// a line, or drive a terminal.
func Inline(text string) string {
	var b strings.Builder
	spaced := false
	for _, r := range text {
		switch {
		case unicode.IsSpace(r):
			if !spaced {
				b.WriteByte(' ')
			}
			spaced = true
			continue
		case hidden(r):
			b.WriteRune(unicode.ReplacementChar)
		case r < unicode.MaxASCII && (unicode.IsPunct(r) || unicode.IsSymbol(r)):
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
		spaced = false
	}
	return strings.TrimSpace(b.String())
}

// Code a review quotes keeps its lines and indentation, but nothing in it
// can drive a terminal.
func Literal(text string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && hidden(r) {
			return unicode.ReplacementChar
		}
		return r
	}, text)
}

// A path or name shown as code, on one line, with delimiters longer than any
// run of backticks inside it, so nothing in it can end the span early.
func Code(text string) string {
	text = strings.Join(strings.Fields(Literal(text)), " ")
	ticks := strings.Repeat("`", longestRun(text, '`')+1)
	if strings.HasPrefix(text, "`") || strings.HasSuffix(text, "`") {
		text = " " + text + " "
	}
	return ticks + text + ticks
}

func longestRun(text string, of rune) int {
	longest, run := 0, 0
	for _, r := range text {
		if r == of {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return longest
}

// Control characters drive a terminal (clearing it, writing to the
// clipboard), and bidirectional overrides make text read other than it is.
func hidden(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
}
