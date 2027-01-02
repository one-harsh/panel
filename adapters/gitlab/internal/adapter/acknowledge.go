package adapter

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// A merge request and a comment can have the same number, so a comment is named
// as in GitLab's links to it, note_3312.
const commentPrefix = "note_"

func (a *Adapter) Acknowledge(ctx context.Context, params surfacev1.AcknowledgeParams) error {
	if params.Request == strconv.Itoa(a.iid) {
		return asRead(a.host.ReactWithEyes(ctx, a.project, a.iid, a.user))
	}
	number, isComment := strings.CutPrefix(params.Request, commentPrefix)
	note, err := strconv.ParseInt(number, 10, 64)
	if !isComment || err != nil || note <= 0 {
		return &surfacev1.NotThisAdapters{Message: fmt.Sprintf(
			"%q did not ask for this: on GitLab the merge request does, named by its number, %d, or a comment on it, named as note_3312", params.Request, a.iid)}
	}
	return asRead(a.host.ReactToCommentWithEyes(ctx, a.project, a.iid, note, a.user))
}
