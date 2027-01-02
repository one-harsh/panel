package opening

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/review"
)

var errNothingToRecheck = errors.New("opening: there is nothing to re-check")

// What a finding's replies, or the comments on the change, may take of an
// opening, newest first: the last word is what a re-check has to weigh.
const maxRepliesBytes = 8 << 10

type Recheck struct {
	opening []inference.Segment
	lens    review.Lens
	shown   []review.CodeRef
}

// Starts with the bytes every partition's opening starts with, so the
// provider reuses what the partitions' Specialists stored.
func PrepareRecheck(r Review, lens review.Lens, earlier, reported []review.Finding, comments []review.Reply, replies map[review.FindingID][]review.Reply, resolvedByAuthor map[review.FindingID]bool, unanswered map[review.FindingID]string) (Recheck, error) {
	if !slices.Contains(lenses, lens) {
		return Recheck{}, fmt.Errorf("opening: lens %q is not one Panel examines through", lens)
	}
	if len(earlier)+len(reported) == 0 {
		return Recheck{}, errNothingToRecheck
	}
	shared, shown := reviewMaterial(r)
	opening := []inference.Segment{{Text: shared, Shared: true}}
	if len(comments) > 0 {
		opening = append(opening, inference.Segment{Text: strings.Join(describeSaid(kindComment, "comments", "the change", comments), "\n\n"), Shared: true})
	}
	var parts []string
	for _, finding := range earlier {
		described := describeForRecheck(finding)
		if resolvedByAuthor[finding.ID] {
			described += "\n\nThe change's author resolved its thread. If it holds, Panel reopens the thread with your reason."
		} else if unanswered[finding.ID] != "" {
			described += "\n\nThe last reply on it has no answer yet. If it holds, Panel answers there with your reason."
		}
		parts = append(parts, wrap(kindEarlierFinding, described))
		parts = append(parts, describeSaid(kindReply, "replies", string(finding.ID), replies[finding.ID])...)
	}
	for _, problem := range reported {
		parts = append(parts, wrap(kindReported, describeFinding(problem)))
	}
	return Recheck{
		opening: append(opening, inference.Segment{Text: strings.Join(parts, "\n\n")}),
		lens:    lens,
		shown:   shown,
	}, nil
}

func (r Recheck) Opening() []inference.Segment {
	return slices.Clone(r.opening)
}

func (r Recheck) Shown() []review.CodeRef {
	return slices.Clone(r.shown)
}

func (r Recheck) Assignment() string {
	return `<assignment role="recheck" lens="` + string(r.lens) + `"/>`
}

// An answer can rest only on a reply the re-check was shown, so what checks its
// answers takes the same ones.
func ShownReplies(replies []review.Reply) []review.Reply {
	first, left := len(replies), maxRepliesBytes
	for first > 0 && len(replies[first-1].Body)+len(replies[first-1].Answer) <= left {
		first--
		left -= len(replies[first].Body) + len(replies[first].Answer)
	}
	return replies[first:]
}

func describeSaid(of kind, plural, on string, replies []review.Reply) []string {
	shown := ShownReplies(replies)
	var parts []string
	if left := len(replies) - len(shown); left > 0 {
		parts = append(parts, fmt.Sprintf("%d earlier or longer %s on %s are not shown.", left, plural, on))
	}
	for _, reply := range shown {
		parts = append(parts, wrap(of, fmt.Sprintf("On %s, from %s:\n%s", on, saidBy(reply), reply.Body)))
		if reply.Answer != "" {
			parts = append(parts, describeAnswer(reply))
		}
	}
	return parts
}

func saidBy(reply review.Reply) string {
	by := "someone who can write to the repository"
	if reply.ByAuthor {
		by = "the change's author"
	}
	if reply.By != "" {
		by = reply.By + ", " + by
	}
	return by
}

func describeForRecheck(f review.Finding) string {
	var b strings.Builder
	b.WriteString(describeFinding(f))
	for _, member := range f.MergedFrom {
		if member.ID != f.ID {
			b.WriteString("\n\nAlso raised as ")
			b.WriteString(describeFinding(review.Finding{
				ID:        member.ID,
				Lens:      member.Lens,
				Severity:  member.Severity,
				Anchor:    member.Anchor,
				Substance: member.Substance,
			}))
		}
	}
	return b.String()
}
