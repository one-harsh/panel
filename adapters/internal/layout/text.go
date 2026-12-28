package layout

import (
	"cmp"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// Where a finding points, said the same way by the summary and by the heading
// of its thread.
func place(anchor surfacev1.Anchor) string {
	path := valueOf(anchor.Path)
	start, end := valueOf(anchor.StartLine), valueOf(anchor.EndLine)
	switch {
	case anchor.Kind == surfacev1.AnchorKindLines && start == end:
		return fmt.Sprintf("%s:%d", path, start)
	case anchor.Kind == surfacev1.AnchorKindLines:
		return fmt.Sprintf("%s:%d–%d", path, start, end)
	case anchor.Kind == surfacev1.AnchorKindFile:
		return path
	}
	return "the change as a whole"
}

// The protocol leaves these fields out when they are empty, so an absent one
// reads as its zero value.
func valueOf[T any](value *T) T {
	if value == nil {
		var zero T
		return zero
	}
	return *value
}

// What escaping a review's text needs is the renderer's to say, so an adapter
// lays a review out with the profile of the surface it publishes to. A profile
// only adds to what every surface needs, so an empty one is still safe.
type Profile struct {
	structural string
	unlink     func(string) string
	host       Host
}

// What an adapter knows of where one review is published. Its links are the
// adapter's own: the review's text never makes one. An address is laid out as
// it is given, so the adapter escapes whatever in it the change's author chose.
type Host struct {
	// The findings, by id, that sit on threads of their own: the review counts
	// them, and leaves what they say to their threads.
	Threaded map[string]bool
	// The address of the thread an earlier review opened, by finding id, for
	// open and closed findings alike.
	Threads map[string]string
	// The address of what a finding points at, as of a head, or none.
	LinkTo     func(surfacev1.Anchor, surfacev1.Revision) string
	Reviewed   surfacev1.Revision
	ReviewedAt string
	// A sentence of the adapter's own, said with the verdict as it is written.
	Notice string
}

// An earlier finding can have no thread, so the head it was raised at is
// checked too.
func (h Host) raisedEarlier(finding surfacev1.Finding) bool {
	_, threaded := h.Threads[finding.ID]
	raisedAt := valueOf(finding.RaisedAt)
	return threaded || raisedAt != "" && raisedAt != h.Reviewed
}

// The head whose lines a finding's anchor names. The change as a whole names
// no lines, so it is at every head.
func (h Host) PlacedAt(finding surfacev1.Finding) surfacev1.Revision {
	if finding.Anchor.Kind == surfacev1.AnchorKindChange {
		return h.Reviewed
	}
	return cmp.Or(valueOf(finding.PlacedAt), valueOf(finding.RaisedAt), h.Reviewed)
}

// Git could not follow a finding's code to the head reviewed, so its anchor
// names lines of an earlier head.
func (h Host) Pinned(finding surfacev1.Finding) bool {
	return h.PlacedAt(finding) != h.Reviewed
}

func (h Host) asOf(at surfacev1.Revision) string {
	if at == "" || at == h.Reviewed {
		return ""
	}
	return " as of " + code(string(at[:min(len(at), 7)]))
}

func (h Host) foundAgain(finding surfacev1.ClosedFinding) bool {
	return finding.FoundAgain != nil && *finding.FoundAgain == h.Reviewed
}

func (p Profile) On(host Host) Profile {
	p.host = host
	return p
}

func linked(text, address string) string {
	if address == "" {
		return text
	}
	return "[" + text + "](" + address + ")"
}

func (p Profile) linkedPlace(anchor surfacev1.Anchor, at surfacev1.Revision) string {
	address := ""
	if p.host.LinkTo != nil {
		address = p.host.LinkTo(anchor, cmp.Or(at, p.host.Reviewed))
	}
	return linked(Place(anchor), address) + p.host.asOf(at)
}

// Only what can start Markdown structure is escaped, so a renderer shows the
// text as it was written, without backslashes.
const structural = "!#()*+-.<>[\\]_`{|}"

var CommonMark = Profile{}

// GitHub strikes text through between tildes, and in the text it has already
// rendered, where a backslash is gone, it links names, issues, commits and
// addresses, and turns :tada: and $x$ into an emoji and a formula.
var GitHub = Profile{structural: "~", unlink: unlinkGitHub}

// GitLab runs a line that starts with a slash as a command. It strikes text
// through between tildes and reads math between dollar signs, and links more
// than GitHub does in the text it has already rendered.
var GitLab = Profile{structural: "~$/", unlink: unlinkGitLab}

// A zero-width space, which a reader does not see and neither GitHub nor GitLab
// links anything across.
const apart = "\u200b"

var (
	// What starts a mention, and an issue's number after # or GH-.
	references = regexp.MustCompile(`(?i)[@#]|\bgh-`)
	// An address with no scheme.
	address = regexp.MustCompile(`(?i)(www)\.`)
	// Both link a commit from the first seven digits of its id, so no more
	// than six are left together.
	commits = regexp.MustCompile(`(?i)([0-9a-f]{4})([0-9a-f]{3})`)
	// The end of an issue's address is linked by itself, whatever stands
	// before it.
	issues = regexp.MustCompile(`(?i)/(issues|pull|discussions)/`)
	emoji  = regexp.MustCompile(`(?i):([a-z0-9_+-]+:)`)
	// What starts a reference on GitLab, including a colored difference and a
	// table of contents in brackets.
	// https://docs.gitlab.com/user/markdown/#gitlab-specific-references
	gitlabReferences = regexp.MustCompile(`[@#!%~&$*\[{]`)
	// An issue in a tracker such as Jira, which GitLab also writes to.
	trackerIssues = regexp.MustCompile(`\b([A-Z][A-Z0-9_]*-)([0-9])`)
)

func unlinkGitHub(text string) string {
	text = references.ReplaceAllString(text, "$0"+apart)
	text = issues.ReplaceAllString(text, "$0"+apart)
	return unlinkCommon(strings.ReplaceAll(text, "$", apart+"$"))
}

func unlinkGitLab(text string) string {
	text = gitlabReferences.ReplaceAllString(text, "$0"+apart)
	text = trackerIssues.ReplaceAllString(text, "$1"+apart+"$2")
	return unlinkCommon(strings.ReplaceAll(text, ">", apart+">"))
}

func unlinkCommon(text string) string {
	text = address.ReplaceAllString(text, "$1"+apart+".")
	text = emoji.ReplaceAllString(text, ":"+apart+"$1")
	text = strings.ReplaceAll(text, "://", ":/"+apart+"/")
	return commits.ReplaceAllString(text, "$1"+apart+"$2"+apart)
}

// Text a review quotes, whether a model wrote it or a file holds it, is shown
// as text: nothing in it can start a heading, a list, a link or markup, break
// a line, or drive a terminal. An ampersand becomes a reference to itself,
// because a numeric character reference such as &#27; is decoded by every
// renderer, into a terminal's escape character among others.
func (p Profile) plain(text string) string { return strings.TrimSpace(p.escape(text)) }

// The same, with what the text marks as code shown as code: no renderer reads
// markup or links anything there. In a table or a line of HTML code could
// still end the cell or the line, so those take plain text.
func (p Profile) inline(text string) string {
	var b strings.Builder
	for text != "" {
		before, marked, after := cutCode(text)
		b.WriteString(p.escape(before))
		if marked != "" {
			b.WriteString(code(marked))
		}
		text = after
	}
	return strings.TrimSpace(b.String())
}

var backticks = regexp.MustCompile("`+")

// A run of backticks marks code up to the next run of the same length, and one
// with no match marks nothing. An adapter finds Panel's own comments by a
// marker in an HTML comment, so code that opens one stays text.
func cutCode(text string) (before, marked, after string) {
	runs := backticks.FindAllStringIndex(text, -1)
	for i := 0; i < len(runs); i++ {
		for j := i + 1; j < len(runs); j++ {
			if runs[j][1]-runs[j][0] != runs[i][1]-runs[i][0] {
				continue
			}
			marked := text[runs[i][1]:runs[j][0]]
			if strings.TrimSpace(marked) != "" && !strings.Contains(marked, "<!--") {
				return text[:runs[i][0]], marked, text[runs[j][1]:]
			}
			i = j
			break
		}
	}
	return text, "", ""
}

func (p Profile) escape(text string) string {
	if p.unlink != nil {
		text = p.unlink(text)
	}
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
		case r == '&':
			b.WriteString("&amp;")
		case strings.ContainsRune(structural+p.structural, r):
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
		spaced = false
	}
	return b.String()
}

// Code a review quotes keeps its lines and indentation, but nothing in it
// can drive a terminal.
func literal(text string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && hidden(r) {
			return unicode.ReplacementChar
		}
		return r
	}, text)
}

// A path or name shown as code, on one line, with delimiters longer than any
// run of backticks inside it, so nothing in it can end the span early.
func code(text string) string {
	text = strings.Join(strings.Fields(literal(text)), " ")
	ticks := strings.Repeat("`", longestRun(text, '`')+1)
	if strings.HasPrefix(text, "`") || strings.HasSuffix(text, "`") {
		text = " " + text + " "
	}
	return ticks + text + ticks
}

func short(revision surfacev1.Revision) string { return code(string(revision[:min(len(revision), 7)])) }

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
