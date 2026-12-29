package adapter

import (
	"slices"

	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// The risks whose answer is not yet on their thread. The reply that reopens a
// thread also holds its answer, so one still to be reopened is not among them.
func (v visible) unanswered(risks []surfacev1.Risk, head surfacev1.Revision) []surfacev1.Risk {
	return slices.DeleteFunc(slices.Clone(risks), func(risk surfacev1.Risk) bool {
		if risk.ID == nil || risk.Answer == nil {
			return true
		}
		thread, threaded := v.threads[*risk.ID]
		return !threaded || slices.Contains(layout.Answered(thread.Replies), risk.Answer.To) ||
			reopensRisk(risk) && !repliedWith(thread, reopenedMarker(head))
	})
}

// GitLab reopens a resolved thread for a reply that does not ask for it resolved.
func answeringReplies(unanswered []surfacev1.Risk, head surfacev1.Revision, before visible, marker string) []reply {
	var replies []reply
	for _, risk := range unanswered {
		body := layout.AnsweredRisk(*risk.Answer, head, layout.GitLab) + "\n\n" + layout.AnsweredMarker(risk.Answer.To) + "\n" + marker + "\n" + layout.RiskMarker(*risk.ID)
		replies = append(replies, reply{*risk.ID, body, before.threads[*risk.ID].Resolved})
	}
	return replies
}

// GitLab can drop a reply as it publishes it.
func finishAnswering(params surfacev1.PublishParams, now visible) error {
	var untold []string
	for _, risk := range now.unanswered(params.Review.Risks, params.Change.Head) {
		untold = append(untold, *risk.ID)
	}
	return notShown("answered risks", untold, now.refused)
}
