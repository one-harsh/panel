package adapter

import (
	"context"
	"strings"

	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func reopens(finding surfacev1.Finding) bool { return finding.Reopen != nil && *finding.Reopen }

const reopenedMarker = "<!-- panel:reopened -->"

// Earlier versions of Panel also named the head in the marker.
func tellsReopening(reply string) bool { return strings.Contains(reply, "<!-- panel:reopened") }

// Naming the review lets only a retry of it skip a thread it told.
func reopenedIn(marker string) string { return reopenedMarker + "\n" + marker }

func reopensRisk(risk surfacev1.Risk) bool {
	return risk.ID != nil && risk.Reopen != nil && *risk.Reopen
}

type toReopen struct {
	id, told, markers string
}

func reopenings(review surfacev1.Publication, head surfacev1.Revision) []toReopen {
	var asked []toReopen
	for _, finding := range review.Findings {
		if reopens(finding) {
			asked = append(asked, toReopen{finding.ID, layout.Reopened(finding, head, true, layout.GitLab), answeredWith(finding.Answer) + layout.ThreadMarker(finding.ID)})
		}
	}
	for _, risk := range review.Risks {
		if reopensRisk(risk) {
			asked = append(asked, toReopen{*risk.ID, layout.ReopenedRisk(risk, head, true, layout.GitLab), answeredWith(risk.Answer) + layout.RiskMarker(*risk.ID)})
		}
	}
	return asked
}

// Returns the threads this review has still to reopen and tell, and the ids of
// those someone other than the change's author resolved, a push included, which
// stand.
func (v visible) unreopened(asked []toReopen, marker string, author int64) (due []toReopen, standing []string) {
	for _, each := range asked {
		thread, threaded := v.threads[each.id]
		switch {
		case !threaded || repliedWith(thread, reopenedIn(marker)):
		case thread.Resolved && thread.ResolvedBy.ID != author:
			standing = append(standing, each.id)
		default:
			due = append(due, each)
		}
	}
	return due, standing
}

// Published, a reply that does not ask for its thread resolved reopens it. Its
// markers keep a retry from telling the reopening or the move again.
func (a *Adapter) reopeningReplies(due []toReopen, moved map[string]surfacev1.Finding, head surfacev1.Revision, marker string) []reply {
	var replies []reply
	for _, each := range due {
		said, moveTold := each.told, ""
		if finding, movedToo := moved[each.id]; movedToo {
			said, moveTold = layout.Moved(finding, true, a.profile(head)), "\n"+layout.MovedMarker(head)
		}
		body := said + "\n\n" + reopenedIn(marker) + moveTold + "\n" + each.markers
		replies = append(replies, reply{each.id, body, false})
	}
	return replies
}

// GitLab can drop a reply as it publishes it, or publish one and leave its
// thread resolved. Only this review's reply counts, so that the author can
// resolve the thread again once a review has told it.
func (a *Adapter) finishReopening(ctx context.Context, params surfacev1.PublishParams, now visible, marker string) error {
	asked := reopenings(params.Review, params.Change.Head)
	for _, each := range asked {
		thread, threaded := now.threads[each.id]
		told := repliedWith(thread, reopenedIn(marker))
		if !threaded || !told || !thread.Resolved || thread.ResolvedBy.ID != a.author {
			continue
		}
		if err := a.host.Unresolve(ctx, a.project, a.iid, thread.ID); err != nil {
			return err
		}
	}
	due, _ := now.unreopened(asked, marker, a.author)
	var untold []string
	for _, each := range due {
		untold = append(untold, each.id)
	}
	return notShown("reopened findings and risks", untold, now.refused)
}
