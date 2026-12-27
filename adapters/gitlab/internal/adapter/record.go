package adapter

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// Just before the review's marker, which ends the summary, so that no text the
// review quotes can pass for it.
var recordIn = regexp.MustCompile(`\n<!-- panel:record:([A-Za-z0-9+/=.]+) -->(\n<!-- panel:review:[0-9a-f]{64} -->)$`)

// The room is in bytes: GitLab documents its limit in characters and enforces
// one in bytes.
func (a *Adapter) hiddenRecord(record *string, room int) string {
	if record == nil {
		return ""
	}
	hidden := "<!-- panel:record:" + *record + " -->\n"
	if len(hidden) > room {
		fmt.Fprintf(a.log, "panel-gitlab: Panel's record of this review, %d characters long, does not fit in the comment with the review, so it is not kept, and the next review covers the whole change\n", len(*record))
		return ""
	}
	return hidden
}

// Only the last review's record is ever read. One that could not be cleared is
// tried again after the next review.
func (a *Adapter) clearRecords(ctx context.Context, now visible) {
	for _, each := range now.recorded {
		cleared := recordIn.ReplaceAllString(each.Body, "$2")
		// Someone else can write a second record into a comment. ReadRecord would
		// trust it once Panel had edited that comment last.
		if each.Note >= now.summary.Note || recordIn.MatchString(cleared) {
			continue
		}
		if err := a.host.EditComment(ctx, a.project, a.iid, each.Note, cleared); err != nil {
			fmt.Fprintf(a.log, "panel-gitlab: an earlier review's record could not be cleared: %v\n", err)
		}
	}
}

// Whatever Panel began last on the merge request has to be an intact summary.
// If a thread is newer, the review it belongs to has none, and an older
// review's record is not used instead.
func (a *Adapter) ReadRecord(ctx context.Context) (surfacev1.ReadRecordResult, error) {
	own, err := a.host.DiscussionsBy(ctx, a.project, a.iid, a.user)
	if err != nil {
		return surfacev1.ReadRecordResult{}, asRead(err)
	}
	if len(own) == 0 {
		return a.noRecord("Panel has not reviewed this merge request before")
	}
	last := slices.MaxFunc(own, func(x, y gitlab.Discussion) int { return cmp.Compare(x.Note, y.Note) })
	body, unedited, err := a.host.UneditedByOthers(ctx, last.Note, a.user)
	if err != nil {
		return surfacev1.ReadRecordResult{}, asRead(err)
	}
	if !unedited {
		return a.noRecord("GitLab does not show that Panel's last comment is as Panel wrote it")
	}
	kept := recordIn.FindStringSubmatch(body)
	if kept == nil {
		return a.noRecord("Panel's last comment holds no record")
	}
	return surfacev1.ReadRecordResult{Record: &kept[1]}, nil
}

func (a *Adapter) noRecord(why string) (surfacev1.ReadRecordResult, error) {
	fmt.Fprintf(a.log, "panel-gitlab: %s, so the whole change is reviewed\n", why)
	return surfacev1.ReadRecordResult{}, nil
}
