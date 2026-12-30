package adapter

import (
	"context"
	"slices"
	"strings"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
)

// Only the review that opens the new thread tells the edited one, so a later
// review does not repeat it. A retry finds the reply by its marker.
func (a *Adapter) leaveEdited(ctx context.Context, own []github.Thread, threads map[string]github.Thread, review int64) []error {
	var failed []error
	for _, edited := range own {
		id, _ := layout.HeldIn(edited.Body)
		fresh, found := threads[id]
		if !edited.Edited || !found || fresh.Review != review ||
			slices.ContainsFunc(edited.Replies, func(reply string) bool { return strings.Contains(reply, layout.ContinuedMarker) }) {
			continue
		}
		if err := a.host.Reply(ctx, a.number, edited, layout.Continued(fresh.Body, fresh.URL)); err != nil {
			failed = append(failed, err)
		}
	}
	return failed
}
