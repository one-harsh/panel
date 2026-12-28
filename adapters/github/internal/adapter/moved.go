package adapter

import (
	"context"
	"slices"
	"strings"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func codeMoved(finding surfacev1.Finding) bool { return finding.MovedFrom != nil }

func (a *Adapter) profile(head surfacev1.Revision) layout.Profile {
	return layout.GitHub.On(layout.Host{LinkTo: func(anchor surfacev1.Anchor, at surfacev1.Revision) string { return linkTo(a.web, at, anchor) }, Reviewed: head})
}

// A finding keeps one thread, so the thread an earlier review opened stays
// where it is and is told where the code went. A thread this review opened is
// at the new place already, and a reopened one is told in its reopening reply.
func (a *Adapter) tellMoves(ctx context.Context, params surfacev1.PublishParams, threads map[string]github.Thread, review int64) error {
	marker := layout.MovedMarker(params.Change.Head)
	var failed []error
	for _, finding := range params.Review.Findings {
		thread, found := threads[finding.ID]
		if !codeMoved(finding) || reopens(finding) || !found || thread.Review == review ||
			slices.ContainsFunc(thread.Replies, func(reply string) bool { return strings.Contains(reply, marker) }) {
			continue
		}
		if err := a.host.Reply(ctx, a.number, thread, layout.Moved(finding, false, a.profile(params.Change.Head))+"\n\n"+marker); err != nil {
			failed = append(failed, err)
		}
	}
	if len(failed) > 0 {
		return notMoved(failed...)
	}
	return nil
}

func notMoved(failed ...error) error {
	return notFinished("telling a thread where its finding's code moved: ", failed...)
}
