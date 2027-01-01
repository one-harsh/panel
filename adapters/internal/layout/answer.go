package layout

import (
	"regexp"
	"strings"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// A long question is cut in the quote: it stands whole where it was asked.
const maxQuote = 300

var paragraphs = regexp.MustCompile(`\n\s*\n`)

// Panel's answer to a question. ask says how to ask for a review on the host,
// such as "comment `/panel`". The question is quoted unless it is empty, as
// where a thread holds both.
func MessageAnswer(answer surfacev1.MessageAnswer, question string, change surfacev1.Change, ask string, profile Profile) string {
	var said []string
	if question != "" {
		said = append(said, "> "+profile.inline(cut(question)))
	}
	if answer.Failed != nil {
		said = append(said, "**I could not answer this:** "+profile.inline(*answer.Failed), "Ask again to retry.")
		return literal(strings.Join(said, "\n\n"))
	}
	for _, paragraph := range paragraphs.Split(valueOf(answer.Text), -1) {
		if laid := profile.inline(paragraph); laid != "" {
			said = append(said, laid)
		}
	}
	if len(answer.Citations) > 0 {
		places := make([]string, len(answer.Citations))
		for i, cited := range answer.Citations {
			places[i] = profile.cited(cited, change)
		}
		said = append(said, "**Code:** "+strings.Join(places, ", "))
	}
	switch valueOf(answer.Next) {
	case surfacev1.AnswerNextReviewStarting:
		said = append(said, "**A review of this change is starting.**")
	case surfacev1.AnswerNextFirstReviewPending:
		said = append(said, "*No review of this change has finished yet, and the first one won't take this conversation into account. "+
			"If it still matters once that review is posted, "+ask+".*")
	case surfacev1.AnswerNextAskForReview:
		said = append(said, "**This may change the verdict.** To review again, "+ask+".")
	}
	return literal(strings.Join(append(said, "*Read at "+short(change.Head)+".*"), "\n\n"))
}

func (p Profile) cited(ref surfacev1.CodeRef, change surfacev1.Change) string {
	anchor := surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: &ref.Path, StartLine: &ref.StartLine, EndLine: &ref.EndLine}
	switch valueOf(ref.At) {
	case surfacev1.CodeRefAtMergeBase:
		return p.linkedPlace(anchor, change.MergeBase)
	// The change names no revision for its target, so there is none to link.
	case surfacev1.CodeRefAtBase:
		return Place(anchor) + " on " + code(change.Target)
	}
	return p.linkedPlace(anchor, change.Head)
}

func cut(text string) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) <= maxQuote {
		return string(runes)
	}
	return strings.TrimSpace(string(runes[:maxQuote])) + "…"
}
