package convener

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
	"github.com/one-harsh/panel/internal/tools/declare"
)

func (c *Convener) joinClosed(ctx context.Context, r *reviewing, composed []review.Finding) (standing []review.Finding, joined []review.FindingID, err error) {
	log := c.logger.WithContext(ctx)
	before := slices.Clone(r.carried)
	named := func(id review.FindingID) int {
		return slices.IndexFunc(before, func(f review.Finding) bool { return f.ID == id })
	}
	for _, finding := range composed {
		at := named(finding.RecursOf)
		if at < 0 || named(finding.ID) >= 0 {
			standing = append(standing, finding)
			continue
		}
		why, err := c.whyStands(ctx, r, before[at], finding)
		if err != nil {
			return nil, nil, err
		}
		if why != "" {
			log.Info("finding raised again stands", logging.Finding(finding.ID), logging.RecursOf(finding.RecursOf), logging.Reason(why))
			standing = append(standing, finding)
			continue
		}
		merged := declare.Merged(r.carried[at], []review.Finding{r.carried[at], finding})
		closure := *merged.Closure
		closure.FoundAgain = r.request.Change.Standing.Head
		merged.Closure = &closure
		r.carried[at] = merged
		for _, origin := range originsOf(finding) {
			joined = append(joined, origin.ID)
		}
		log.Info("finding raised again joins the closed one: nothing either rests on changed since", logging.Finding(finding.ID), logging.RecursOf(finding.RecursOf))
	}
	return standing, joined, nil
}

// Nothing is silently lost: any doubt that the code is unchanged is a reason to
// stand.
func (c *Convener) whyStands(ctx context.Context, r *reviewing, closed, again review.Finding) (string, error) {
	if closed.Closure.Cause == review.ClosureFixed {
		return "the earlier finding was fixed", nil
	}
	if again.Severity == review.SeverityBlocking && closed.Severity != review.SeverityBlocking {
		return "it is blocking, and the earlier finding was advisory", nil
	}
	here, there := restingOn(again), restingOn(closed)
	if len(here) == 0 || len(there) == 0 {
		return "one of the two rests on no lines to compare", nil
	}
	then := r.whenClosed(closed)
	moved, known, err := c.between(ctx, then.Head, r.request.Change.Standing.Head)
	if err != nil {
		return "", err
	}
	if !known {
		return "the head the earlier finding closed at is not known in this checkout", nil
	}
	changed := func(refs []review.CodeRef, across []review.Hunk) bool {
		return slices.ContainsFunc(refs, func(ref review.CodeRef) bool {
			switch ref.At {
			case review.SideMergeBase:
				return then.MergeBase != r.request.Change.Standing.MergeBase
			case review.SideBase:
				return then.Base != r.request.BaseRevision
			}
			return touched(linesOf(ref), across)
		})
	}
	old := reversed(moved)
	// Code added right above or below lines changes none of them. A finding
	// that rests on the added code cites it.
	changedThen := func(refs []review.CodeRef) bool {
		return slices.ContainsFunc(refs, func(ref review.CodeRef) bool {
			return changed([]review.CodeRef{ref}, slices.DeleteFunc(slices.Clone(old), func(m review.Hunk) bool { return addedBeside(ref, m) }))
		})
	}
	if changed(here, moved) {
		return "the code it rests on changed since", nil
	}
	for _, recheck := range closed.Rechecks {
		if recheck.Result == review.RecheckWithdrawn && changedThen(recheck.Citations) {
			return "the code the withdrawal rests on changed since", nil
		}
	}
	if len(moved) == 0 && !changed(there, nil) {
		return "", nil
	}
	// Each finding cites lines at the head it was raised at, and its anchors
	// are at the heads they were placed at. A merge does not say which head
	// each citation is of, so every one is tried.
	for _, at := range placesOf(closed) {
		earlier, known, err := c.between(ctx, at, then.Head)
		if err != nil {
			return "", err
		}
		if !known {
			return "the head the earlier finding was raised at is not known in this checkout", nil
		}
		if changedThen(atHead(there, earlier)) {
			return "the code the earlier finding rests on changed since", nil
		}
	}
	return "", nil
}

// The hunk is reversed, so what was added is what it takes away.
func addedBeside(ref review.CodeRef, added review.Hunk) bool {
	return added.NewLines == 0 && added.OldLines > 0 && ref.StartLine > 0 && (added.NewStart < ref.StartLine || added.NewStart >= ref.EndLine)
}

func placesOf(finding review.Finding) []review.Revision {
	var heads, placed []review.Revision
	for _, origin := range originsOf(finding) {
		heads, placed = append(heads, origin.RaisedAt), append(placed, origin.PlacedAt)
	}
	for _, at := range append(placed, finding.PlacedAt) {
		if at != "" && !slices.Contains(heads, at) {
			heads = append(heads, at)
		}
	}
	return heads
}

func (r *reviewing) whenClosed(closed review.Finding) tools.Trees {
	previous := r.request.Previous
	wasOpen := slices.ContainsFunc(previous.Findings, func(f review.Finding) bool { return f.ID == closed.ID && f.Closure == nil })
	switch {
	case wasOpen && closed.Closure.Cause != review.ClosureResolvedByPerson:
		return tools.Trees{Standing: r.request.Change.Standing, Base: r.request.BaseRevision}
	// A surface does not say which head a person resolved a thread at, so code
	// pushed since the previous review may be newer than the closure.
	case wasOpen, closed.Closure.At == previous.Change.Standing.Head:
		return tools.Trees{Standing: previous.Change.Standing, Base: previous.BaseRevision}
	}
	return tools.Trees{Standing: review.Standing{Head: closed.Closure.At}}
}

func (c *Convener) between(ctx context.Context, from, to review.Revision) ([]review.Hunk, bool, error) {
	switch from {
	case to:
		return nil, true, nil
	case "":
		return nil, false, nil
	}
	if _, err := c.reader.Resolve(ctx, string(from)); errors.Is(err, repository.ErrUnknownRef) {
		return nil, false, nil
	} else if err != nil {
		return nil, false, fmt.Errorf("convener: the head of an earlier finding: %w", err)
	}
	hunks, err := c.reader.Hunks(ctx, from, to)
	if err != nil {
		return nil, false, fmt.Errorf("convener: what changed since an earlier finding: %w", err)
	}
	return hunks, true, nil
}

func restingOn(finding review.Finding) []review.CodeRef {
	refs := slices.Clone(finding.Citations)
	for _, anchor := range anchorsOf(finding) {
		if anchor.Kind != review.AnchorChange {
			refs = append(refs, review.CodeRef{Path: anchor.Path, StartLine: anchor.StartLine, EndLine: anchor.EndLine})
		}
	}
	return refs
}

func atHead(citations []review.CodeRef, moved []review.Hunk) []review.CodeRef {
	now := slices.Clone(citations)
	for i, ref := range citations {
		if ref.At == review.SideMergeBase {
			continue
		}
		for _, m := range moved {
			if cmp.Or(m.OldPath, m.Path) != ref.Path {
				continue
			}
			now[i].Path = m.Path
			last, grown := m.OldStart+max(m.OldLines, 1)-1, m.NewLines-m.OldLines
			if last < ref.StartLine {
				now[i].StartLine += grown
			}
			// Code added right below the last line is no part of it.
			if last < ref.EndLine || last == ref.EndLine && m.OldLines > 0 {
				now[i].EndLine += grown
			}
		}
		now[i].EndLine = max(now[i].StartLine, now[i].EndLine)
	}
	return now
}

func linesOf(ref review.CodeRef) review.Hunk {
	if ref.StartLine == 0 {
		return review.Hunk{Path: ref.Path}
	}
	return review.Hunk{Path: ref.Path, NewStart: ref.StartLine, NewLines: ref.EndLine - ref.StartLine + 1}
}
