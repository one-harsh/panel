package adapter

import (
	"context"
	"fmt"
	"strconv"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// On GitLab an event of the merge request asks for a review, never a comment,
// so the merge request itself is marked.
func (a *Adapter) Acknowledge(ctx context.Context, params surfacev1.AcknowledgeParams) error {
	if params.Request != strconv.Itoa(a.iid) {
		return &surfacev1.NotThisAdapters{Message: fmt.Sprintf("%q did not ask for this review: on GitLab the merge request does, named by its number, %d", params.Request, a.iid)}
	}
	return asRead(a.host.ReactWithEyes(ctx, a.project, a.iid, a.user))
}
