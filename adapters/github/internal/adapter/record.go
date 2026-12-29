package adapter

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// GitHub lets nobody but the App that made a check run change it, which a
// review or a comment does not promise.
const checkName = "Panel"

// Of a check run's summary, and of its text.
const maxCheckText = 65_535

// Written once the review is out, so no record exists of a review nobody can
// see. Only a retry can find one there already.
func (a *Adapter) keepRecord(ctx context.Context, params surfacev1.PublishParams, review int64, retry bool) error {
	if params.Record == nil {
		return nil
	}
	reference := recordReference(a.number, params.Key)
	if retry {
		runs, err := a.host.OwnCheckRuns(ctx, params.Change.Head)
		if err != nil {
			return recordNotKept(err)
		}
		if slices.ContainsFunc(runs, func(run github.CheckRun) bool { return run.Reference == reference }) {
			fmt.Fprintln(a.log, "panel-github: an earlier attempt wrote this review's check run, so it is not written again")
			return nil
		}
	}
	conclusion, judgement := concluded(params.Actions.Check)
	visible := fmt.Sprintf("Panel's review is [on the pull request](%s%s. This check keeps Panel's own record of it, and %s.",
		a.web, a.linkEnd(review), judgement)
	summary, text, fits := spread(visible, *params.Record)
	if !fits {
		fmt.Fprintf(a.log, "panel-github: Panel's record of this review, %d characters long, is more than a check run holds, so it is not kept, and the next review covers the whole change\n", len(*params.Record))
		summary = visible + "\n\nThe record was too long for GitHub to hold, so the next review covers the whole change."
	}
	run := github.CheckRun{
		Head: params.Change.Head, Name: checkName, Reference: reference, Conclusion: conclusion,
		Title: layout.Verdict(params.Review.Verdict.Outcome), Summary: summary, Text: text,
	}
	if err := a.host.CreateCheckRun(ctx, run); err != nil {
		return recordNotKept(err)
	}
	return nil
}

func concluded(check surfacev1.ActionsCheck) (conclusion, judgement string) {
	switch check {
	case surfacev1.ActionsCheckFailure:
		return "failure", "fails because the change is blocked"
	case surfacev1.ActionsCheckSuccess:
		return "success", "passes because the change is approvable"
	}
	return "neutral", "is no judgement on merging"
}

// A record grows with every finding its change has had, so it takes the
// summary's room and then the text's. Each part says which it is and of how
// many, so one missing or out of place is never read back as a whole record.
func spread(visible, record string) (summary, text string, fits bool) {
	part := func(number, of int, held string) string {
		return fmt.Sprintf("<!-- panel:record:%d/%d:%s -->", number, of, held)
	}
	visible += "\n\n"
	marks := len(part(1, 2, ""))
	first, rest := maxCheckText-len(visible)-marks, maxCheckText-marks
	switch {
	case len(record) <= first:
		return visible + part(1, 1, record), "", true
	case len(record) <= first+rest:
		return visible + part(1, 2, record[:first]), part(2, 2, record[first:]), true
	}
	return "", "", false
}

func reviewedMarker(head surfacev1.Revision) string {
	return fmt.Sprintf("<!-- panel:reviewed:%s -->", head)
}

// At the very end, so that no text the review quotes can pass for it.
var reviewedIn = regexp.MustCompile(`<!-- panel:reviewed:([0-9a-f]+) -->\r?\n<!-- panel:review:[0-9a-f]{64} -->$`)

// The record is on the commit that was reviewed. GitHub moves an approval to the
// new head when a rebase leaves the diff the same, so the commit GitHub gives is
// used only for a review that does not name its own. Others can edit a review, so
// the commit it names only says where to look: the check run found there has to
// be this review's.
func reviewedHead(review github.Review) surfacev1.Revision {
	if named := reviewedIn.FindStringSubmatch(review.Body); named != nil {
		return surfacev1.Revision(named[1])
	}
	return review.Head
}

func (a *Adapter) ReadRecord(ctx context.Context) (surfacev1.ReadRecordResult, error) {
	reviews, err := a.host.OwnReviews(ctx, a.number)
	if err != nil {
		return surfacev1.ReadRecordResult{}, asRead(err)
	}
	// GitHub also lists each reply on a thread as a review.
	reviews = slices.DeleteFunc(reviews, func(review github.Review) bool { return !strings.Contains(review.Body, reviewMarker) })
	if len(reviews) == 0 {
		fmt.Fprintln(a.log, "panel-github: Panel has not reviewed this pull request before, so there is no record to read")
		return surfacev1.ReadRecordResult{}, nil
	}
	last := reviews[len(reviews)-1]
	reviewed := reviewedHead(last)
	runs, err := a.host.OwnCheckRuns(ctx, reviewed)
	var refused *github.Refused
	if errors.As(err, &refused) {
		// TODO: confirm that GitHub returns this error for a deleted commit.
		fmt.Fprintf(a.log, "panel-github: GitHub no longer holds the commit of Panel's last review, so it has no record: %v\n", refused)
		return surfacev1.ReadRecordResult{}, nil
	}
	if err != nil {
		return surfacev1.ReadRecordResult{}, asRead(err)
	}
	for _, run := range runs {
		if !strings.HasPrefix(run.Reference, pullReference(a.number)) || !strings.Contains(run.Summary, a.linkEnd(last.ID)) {
			continue
		}
		record, whole := gather(run.Summary, run.Text)
		if !whole {
			fmt.Fprintf(a.log, "panel-github: the check run of Panel's last review, at %s, holds no whole record\n", reviewed)
			return surfacev1.ReadRecordResult{}, nil
		}
		return surfacev1.ReadRecordResult{Record: &record}, nil
	}
	fmt.Fprintf(a.log, "panel-github: no check run keeps a record of Panel's last review, at %s\n", reviewed)
	return surfacev1.ReadRecordResult{}, nil
}

var recordPart = regexp.MustCompile(`<!-- panel:record:(\d/\d):([A-Za-z0-9+/=.]+) -->$`)

// The inverse of spread. Any other content is rejected.
func gather(summary, text string) (record string, whole bool) {
	first, second := recordPart.FindStringSubmatch(summary), recordPart.FindStringSubmatch(text)
	switch {
	case first != nil && first[1] == "1/1" && text == "":
		return first[2], true
	case first != nil && first[1] == "1/2" && second != nil && second[1] == "2/2":
		return first[2] + second[2], true
	}
	return "", false
}

// Identifies which review a check run belongs to. Only the end of the link is
// compared, because the start changes if the repository is renamed.
func (a *Adapter) linkEnd(review int64) string {
	return fmt.Sprintf("/pull/%d#pullrequestreview-%d)", a.number, review)
}

// The pull request too, since two can share a head; the key hashed, as in the
// review's marker, since it is any text.
func recordReference(number int, key string) string {
	return fmt.Sprintf("%s%x", pullReference(number), sha256.Sum256([]byte(key)))
}

func pullReference(number int) string { return fmt.Sprintf("pull/%d/", number) }

func recordNotKept(err error) error {
	return notFinished("keeping Panel's record of the review: ", err)
}
