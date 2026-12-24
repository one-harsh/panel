package adapter

import (
	"context"
	"slices"
	"strings"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const closedMarker = "<!-- panel:closed -->"

func isFixed(finding surfacev1.ClosedFinding) bool {
	return finding.Cause == surfacev1.ClosedFindingCauseFixed
}

// Every review lists all the findings its change has closed, so a thread that
// already has Panel's reply is skipped. The reply is posted last: a thread that
// has one needs nothing more, even if a person has reopened it since.
func (a *Adapter) closeThreads(ctx context.Context, closed []surfacev1.ClosedFinding, threads map[string]github.Thread) error {
	for _, finding := range closed {
		thread, found := threads[finding.ID]
		if !found || !isFixed(finding) || slices.ContainsFunc(thread.Replies, func(reply string) bool { return strings.Contains(reply, closedMarker) }) {
			continue
		}
		var err error
		if a.access.Resolve {
			err = a.host.Resolve(ctx, a.number, thread)
		} else {
			err = a.host.Collapse(ctx, thread)
		}
		if err != nil {
			return err
		}
		if err := a.host.Reply(ctx, a.number, thread, layout.Closed(finding, layout.GitHub)+"\n\n"+closedMarker); err != nil {
			return err
		}
	}
	return nil
}

func notClosed(err error) error {
	return &surfacev1.CouldNotPublish{Message: "replying on a fixed finding's thread: " + said(err), Published: true, Retryable: surfacev1.Retryable(err)}
}
