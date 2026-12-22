package layout

import (
	"fmt"
	"strings"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// Collapsed where a Markdown reader can fold the details away; not collapsed
// where nothing folds, as in a terminal.
func Markdown(publication surfacev1.Publication, profile Profile, collapsed bool) string {
	return document(compose(publication, profile), valueOf(publication.Trailer), collapsed, profile)
}

func document(report composed, trailer string, collapsed bool, profile Profile) string {
	var b strings.Builder
	b.WriteString(report.summary)
	for _, details := range []section{report.closed, report.details} {
		if details.body == "" {
			continue
		}
		if collapsed {
			fmt.Fprintf(&b, "\n\n<details>\n<summary>%s</summary>\n\n%s\n\n</details>", profile.inline(details.title), details.body)
		} else {
			fmt.Fprintf(&b, "\n\n## %s\n\n%s", profile.inline(details.title), details.body)
		}
	}
	// In one document, what blocks is never found among the advisories.
	// Nothing is silently lost: a thread that is not blocking is advisory.
	var blocking, advisory []thread
	for _, thread := range report.threads {
		if thread.severity == surfacev1.FindingSeverityBlocking {
			blocking = append(blocking, thread)
		} else {
			advisory = append(advisory, thread)
		}
	}
	for _, group := range []struct {
		title   string
		threads []thread
	}{{"Blocking", blocking}, {"Advisory", advisory}} {
		if len(group.threads) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n\n## %s (%d)\n", group.title, len(group.threads))
		for _, thread := range group.threads {
			fmt.Fprintf(&b, "\n### %s\n\n%s\n", code(place(thread.anchor)), thread.body)
		}
	}
	document := b.String()
	if trailer != "" {
		document = strings.TrimRight(document, "\n")
		if collapsed {
			document += "\n\n<sub>" + trailer + "</sub>"
		} else {
			document += "\n\n*" + trailer + "*"
		}
	}
	// Whatever reaches a reader, a review's text never carries a control
	// character to their screen.
	return literal(document) + "\n"
}
