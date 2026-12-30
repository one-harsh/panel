package adapter

import (
	"context"
	"slices"
	"strings"

	"github.com/one-harsh/panel/adapters/internal/layout"
)

// Only the review that opens the new thread tells the edited one, so a later
// review does not repeat it. The new thread has an address only once it is
// published, so the reply is not one of the drafts.
func (a *Adapter) leaveEdited(ctx context.Context, now visible, marker string) error {
	for _, edited := range now.edited {
		id, _ := layout.HeldIn(edited.Body)
		fresh, found := now.threads[id]
		if !found || !strings.Contains(fresh.Body, marker) ||
			slices.ContainsFunc(edited.Replies, func(reply string) bool { return strings.Contains(reply, layout.ContinuedMarker) }) {
			continue
		}
		if err := a.host.Reply(ctx, a.project, a.iid, edited.ID, layout.Continued(fresh.Body, a.addressOf(fresh))); err != nil {
			return err
		}
	}
	return nil
}
