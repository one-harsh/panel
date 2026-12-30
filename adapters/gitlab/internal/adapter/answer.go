package adapter

import (
	"slices"

	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

type toAnswer struct {
	id, to, told, marker string
	// The marker of the reply that also holds the answer: the one that reopens
	// the thread or tells where the code moved.
	within string
}

func answers(review surfacev1.Publication, head surfacev1.Revision) []toAnswer {
	var asked []toAnswer
	for _, finding := range review.Findings {
		if finding.Answer == nil {
			continue
		}
		within := ""
		if reopens(finding) {
			within = reopenedMarker(head)
		} else if finding.MovedFrom != nil {
			within = layout.MovedMarker(head)
		}
		asked = append(asked, toAnswer{finding.ID, finding.Answer.To, layout.AnsweredFinding(*finding.Answer, head, layout.GitLab), layout.ThreadMarker(finding.ID), within})
	}
	for _, risk := range review.Risks {
		if risk.ID == nil || risk.Answer == nil {
			continue
		}
		within := ""
		if reopensRisk(risk) {
			within = reopenedMarker(head)
		}
		asked = append(asked, toAnswer{*risk.ID, risk.Answer.To, layout.AnsweredRisk(*risk.Answer, head, layout.GitLab), layout.RiskMarker(*risk.ID), within})
	}
	return asked
}

func answeredWith(answer *surfacev1.Answer) string {
	if answer == nil {
		return ""
	}
	return layout.AnsweredMarker(answer.To) + "\n"
}

func (v visible) unanswered(asked []toAnswer) []toAnswer {
	return slices.DeleteFunc(asked, func(each toAnswer) bool {
		thread, threaded := v.threads[each.id]
		return !threaded || slices.Contains(layout.Answered(thread.Replies), each.to) || each.within != "" && !repliedWith(thread, each.within)
	})
}

// GitLab reopens a resolved thread for a reply that does not ask for it resolved.
func answeringReplies(unanswered []toAnswer, before visible, marker string) []reply {
	var replies []reply
	for _, each := range unanswered {
		body := each.told + "\n\n" + layout.AnsweredMarker(each.to) + "\n" + marker + "\n" + each.marker
		replies = append(replies, reply{each.id, body, before.threads[each.id].Resolved})
	}
	return replies
}

// GitLab can drop a reply as it publishes it.
func finishAnswering(params surfacev1.PublishParams, now visible) error {
	var untold []string
	for _, each := range now.unanswered(answers(params.Review, params.Change.Head)) {
		untold = append(untold, each.id)
	}
	return notShown("answered findings and risks", untold, now.refused)
}
