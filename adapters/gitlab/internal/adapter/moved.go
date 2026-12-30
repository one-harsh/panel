package adapter

import (
	"slices"
	"strings"

	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func (a *Adapter) profile(head surfacev1.Revision) layout.Profile {
	return layout.GitLab.On(layout.Host{LinkTo: a.link, Reviewed: head})
}

// A finding keeps one thread, so the thread an earlier review opened stays where
// it is and is told where the code went, once for the head reviewed. Returns the
// findings told alone, and those told in the reply that reopens their thread.
func (v visible) unmoved(findings []surfacev1.Finding, reopening []toReopen, head surfacev1.Revision, marker string) (alone []surfacev1.Finding, withReopen map[string]surfacev1.Finding) {
	withReopen = map[string]surfacev1.Finding{}
	for _, finding := range findings {
		thread, threaded := v.threads[finding.ID]
		switch {
		case finding.MovedFrom == nil || !threaded || strings.Contains(thread.Body, marker) || repliedWith(thread, layout.MovedMarker(head)):
		case slices.ContainsFunc(reopening, func(due toReopen) bool { return due.id == finding.ID }):
			withReopen[finding.ID] = finding
		default:
			alone = append(alone, finding)
		}
	}
	return alone, withReopen
}

// A reply leaves its thread resolved or open as it was.
func (a *Adapter) movingReplies(unmoved []surfacev1.Finding, head surfacev1.Revision, before visible, marker string) []reply {
	var replies []reply
	for _, finding := range unmoved {
		body := layout.Moved(finding, false, a.profile(head)) + "\n\n" + marker + "\n" + layout.MovedMarker(head) + "\n" + answeredWith(finding.Answer) + layout.ThreadMarker(finding.ID)
		replies = append(replies, reply{finding.ID, body, before.threads[finding.ID].Resolved})
	}
	return replies
}

// GitLab can drop a reply as it publishes it. A move told with a reopening is
// checked with the reopening.
func (a *Adapter) finishMoving(params surfacev1.PublishParams, now visible, marker string) error {
	reopening, _ := now.unreopened(reopenings(params.Review, params.Change.Head), params.Change.Head, a.author)
	unmoved, _ := now.unmoved(params.Review.Findings, reopening, params.Change.Head, marker)
	var untold []string
	for _, finding := range unmoved {
		untold = append(untold, finding.ID)
	}
	return notShown("moved findings", untold, now.refused)
}
