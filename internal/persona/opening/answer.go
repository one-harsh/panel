package opening

import (
	"fmt"
	"slices"
	"strings"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/review"
)

const AnswerTask = `<assignment role="answer"/>`

type Asked struct {
	Question review.Reply
	// Oldest first.
	Before []review.Reply
	// Nil when Panel has not reviewed the change.
	Previous *review.Artifact
	Head     review.Revision
	// Nil when it was asked in the main conversation.
	On *Thread
}

type Thread struct {
	// The id of the finding or risk it is for, empty on people's own.
	Of     string
	Anchor review.Anchor
	// Who resolved it, empty while unresolved, and always on people's own.
	Resolved string
	// Oldest first, before the question.
	Said []review.Reply
}

type Answering struct {
	opening []inference.Segment
	shown   []review.CodeRef
}

// The change leads, as in the Scout's own opening, so a second question on an
// unmoved change starts with the bytes of the first.
func PrepareAnswer(surveyed Surveyed, asked Asked) Answering {
	var parts []string
	if asked.Previous == nil {
		parts = append(parts, "There is no earlier review of this change to show.")
	} else {
		parts = append(parts, lastReview(*asked.Previous, asked.Head)...)
	}
	parts = append(parts, describeBefore(asked.Before)...)
	from := "From "
	if asked.On != nil {
		parts = append(parts, describeThread(*asked.On)...)
		if asked.On.Of == "" {
			from = "On " + describeAnchor(asked.On.Anchor) + ", from "
		}
	}
	parts = append(parts, wrap(kindQuestion, from+saidBy(asked.Question)+":\n"+asked.Question.Body))
	return Answering{
		opening: append(surveyed.Opening(), inference.Segment{Text: strings.Join(parts, "\n\n")}),
		shown:   surveyed.Shown(),
	}
}

func (a Answering) Opening() []inference.Segment { return slices.Clone(a.opening) }

func (a Answering) Shown() []review.CodeRef { return slices.Clone(a.shown) }

func lastReview(previous review.Artifact, head review.Revision) []string {
	var parts []string
	reviewed := previous.Change.Standing.Head
	parts = append(parts, "What follows is Panel's last review as it was published; people may have settled some of it since.")
	if reviewed != head {
		parts = append(parts, fmt.Sprintf("It reviewed %s, and the change is now at %s.", reviewed, head))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Verdict: %s", previous.Verdict.Outcome)
	for _, holds := range previous.Verdict.Holds {
		if holds != previous.Verdict.Outcome {
			fmt.Fprintf(&b, "\nAlso: %s", holds)
		}
	}
	for _, shortfall := range previous.Coverage.Shortfalls {
		fmt.Fprintf(&b, "\nFell short: %s", shortfall.Reason)
	}
	fmt.Fprintf(&b, "\nSummary: %s", previous.Summary)
	parts = append(parts, wrap(kindLastReview, b.String()))
	for _, finding := range previous.Findings {
		parts = append(parts, wrap(kindEarlierFinding, describeEarlier(finding)))
	}
	for _, risk := range previous.Risks {
		status := "Status: open, raised by the Scout"
		if risk.Source == review.RiskFromRules {
			status = "Status: open, raised by the rules"
		}
		parts = append(parts, wrap(kindRisk, status+"\n"+describeRisk(risk)))
	}
	for _, closed := range previous.ClosedRisks {
		status := "Status: closed as " + string(closed.Cause)
		if closed.Reason != "" {
			status += ", because " + closed.Reason
		}
		parts = append(parts, wrap(kindRisk, status+"\n"+describeRisk(closed.Risk)))
	}
	return parts
}

func describeThread(on Thread) []string {
	if on.Of == "" {
		return append([]string{"The question was asked on a thread that people opened on the code."},
			describeSaid(kindReply, "replies", describeAnchor(on.Anchor), on.Said)...)
	}
	state := "nobody has resolved"
	if on.Resolved != "" {
		state = on.Resolved + " has resolved"
	}
	return append([]string{"The question was asked on the thread of " + on.Of + ", which " + state + "."},
		describeSaid(kindReply, "replies", on.Of, on.Said)...)
}

func describeBefore(before []review.Reply) []string {
	shown := ShownReplies(before)
	var parts []string
	if left := len(before) - len(shown); left > 0 {
		parts = append(parts, fmt.Sprintf("%d earlier or longer questions and their answers are not shown.", left))
	}
	for _, each := range shown {
		parts = append(parts, wrap(kindEarlierQuestion, "From "+saidBy(each)+":\n"+each.Body), describeAnswer(each))
	}
	return parts
}

func describeAnswer(asked review.Reply) string {
	return wrap(kindEarlierAnswer, "From Panel:\n"+asked.Answer)
}
