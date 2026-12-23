package adapter

import (
	"context"
	"crypto/sha256"
	"fmt"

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
		kept, err := a.host.HasCheckRun(ctx, params.Change.Head, reference)
		if err != nil {
			return recordNotKept(err)
		}
		if kept {
			fmt.Fprintln(a.log, "panel-github: an earlier attempt wrote this review's check run, so it is not written again")
			return nil
		}
	}
	visible := fmt.Sprintf("Panel's review is [on the pull request](%s/pull/%d#pullrequestreview-%d). This check keeps Panel's own record of it, and is no judgement on merging.",
		a.web, a.number, review)
	summary, text, fits := spread(visible, *params.Record)
	if !fits {
		fmt.Fprintf(a.log, "panel-github: Panel's record of this review, %d characters long, is more than a check run holds, so it is not kept, and the next review covers the whole change\n", len(*params.Record))
		summary = visible + "\n\nThe record was too long for GitHub to hold, so the next review covers the whole change."
	}
	run := github.CheckRun{
		Head: params.Change.Head, Name: checkName, Reference: reference,
		Title: layout.Verdict(params.Review.Verdict.Outcome), Summary: summary, Text: text,
	}
	if err := a.host.CreateCheckRun(ctx, run); err != nil {
		return recordNotKept(err)
	}
	return nil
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

// The pull request too, since two can share a head; the key hashed, as in the
// review's marker, since it is any text.
func recordReference(number int, key string) string {
	return fmt.Sprintf("pull/%d/%x", number, sha256.Sum256([]byte(key)))
}

// The review is out, and only CouldNotPublish can say so, whatever failed.
func recordNotKept(err error) error {
	return &surfacev1.CouldNotPublish{Message: "keeping Panel's record of the review: " + said(err), Published: true, Retryable: surfacev1.Retryable(err)}
}
