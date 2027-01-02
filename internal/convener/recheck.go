package convener

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools/declare"
)

const closedByPanel = "Panel"

// One job for each lens that raised a finding still open, covering all of
// them, or on an unmoved change those with something new to weigh. A lens since
// turned off has none, so what it raised stays open for a person to resolve. It
// also checks the problems Panel reported for that lens in answers.
func (c *Convener) rechecks(ctx context.Context, r *reviewing) ([]lensJob, error) {
	open := stillOpen(r.carried)
	if r.unmoved() {
		open, r.told = r.toWeigh(open)
	}
	if len(open)+len(r.reported) == 0 {
		return nil, nil
	}
	changed := map[review.Revision]map[string]bool{}
	var jobs []lensJob
	for _, lens := range r.applied.Lenses {
		job := lensJob{lens: lens}
		var findings []review.Finding
		for _, finding := range open {
			if !slices.Contains(raisedBy(finding), lens) {
				continue
			}
			foundAt := foundAt(finding, lens, r.request.Previous.Change)
			untouched, err := c.untouched(ctx, r, finding, foundAt, changed)
			if err != nil {
				return nil, err
			}
			findings = append(findings, finding)
			job.earlier = append(job.earlier, declare.Earlier{Finding: finding, FoundAt: foundAt, Untouched: untouched, Replies: r.said(finding.ID),
				ResolvedByAuthor: r.resolvedByAuthor[finding.ID], Unanswered: r.unanswered[finding.ID] != ""})
		}
		var reported []review.Finding
		for _, problem := range r.reported {
			if problem.Lens == lens {
				reported = append(reported, problem)
				job.earlier = append(job.earlier, declare.Earlier{Finding: problem, Reported: true})
			}
		}
		if len(job.earlier) == 0 {
			continue
		}
		prepared, err := opening.PrepareRecheck(c.common(r), lens, findings, reported, r.comments, r.replies, r.resolvedByAuthor, r.unanswered)
		if err != nil {
			return nil, fmt.Errorf("convener: %w", err)
		}
		job.opening, job.shown, job.task = prepared.Opening(), prepared.Shown(), prepared.Assignment()
		jobs = append(jobs, job)
	}
	c.logger.WithContext(ctx).Info("earlier findings to re-check", logging.Carried(len(open)), logging.Rechecks(len(jobs)))
	return jobs, nil
}

// What a re-check was shown that can withdraw or accept a finding.
func (r *reviewing) said(on review.FindingID) []review.Reply {
	return slices.Concat(opening.ShownReplies(r.comments), opening.ShownReplies(r.replies[on]))
}

func raisedBy(finding review.Finding) []review.Lens {
	var lenses []review.Lens
	for _, origin := range originsOf(finding) {
		if !slices.Contains(lenses, origin.Lens) {
			lenses = append(lenses, origin.Lens)
		}
	}
	return lenses
}

// The revisions where the lens raised the finding or confirmed that it holds.
func foundAt(finding review.Finding, lens review.Lens, earlier review.Change) []review.Revision {
	var at []review.Revision
	for _, origin := range originsOf(finding) {
		if origin.Lens == lens {
			// Older artifacts have no RaisedAt, so use the previous review's head.
			at = append(at, cmp.Or(origin.RaisedAt, earlier.Standing.Head))
		}
	}
	for _, recheck := range finding.Rechecks {
		if recheck.Lens == lens && recheck.Result == review.RecheckHolds {
			at = append(at, recheck.At)
		}
	}
	return at
}

// A finding can only be fixed if code changed after it was last confirmed.
// This returns the revisions where the finding was confirmed and none of its
// files have changed since. For those, the fix must cite another changed file.
// A revision missing from the checkout is skipped unless the previous review's
// fingerprints cover it.
func (c *Convener) untouched(ctx context.Context, r *reviewing, finding review.Finding, foundAt []review.Revision, changed map[review.Revision]map[string]bool) ([]declare.Untouched, error) {
	if requoted(finding.Quotes, r.request.Previous.Change, r.request.Change) {
		return nil, nil
	}
	var untouched []declare.Untouched
	for _, at := range foundAt {
		paths, compared := changed[at]
		if !compared {
			var err error
			if paths, err = c.changedSince(ctx, r, at); err != nil {
				return nil, err
			}
			changed[at] = paths
		}
		if paths != nil && !restsOn(finding, paths) {
			untouched = append(untouched, declare.Untouched{Since: at, Changed: paths})
		}
	}
	return untouched, nil
}

// Returns nil if the revision is not in the checkout, e.g. after a force-push,
// and the recorded fingerprints do not cover it.
func (c *Convener) changedSince(ctx context.Context, r *reviewing, since review.Revision) (map[string]bool, error) {
	if _, err := c.reader.Resolve(ctx, string(since)); errors.Is(err, repository.ErrUnknownRef) {
		if changed, recorded := r.changedByFingerprint(since); recorded {
			c.logger.WithContext(ctx).Info("the head earlier findings were found at is not in this checkout: files are compared by their recorded fingerprints", logging.PreviousHead(since))
			return changed, nil
		}
		c.logger.WithContext(ctx).Warn("the head earlier findings were found at is not in this checkout: a cited fix closes them, whatever changed", logging.PreviousHead(since))
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("convener: the head an earlier finding was found at: %w", err)
	}
	hunks, err := c.reader.Hunks(ctx, since, r.request.Change.Standing.Head)
	if err != nil {
		return nil, fmt.Errorf("convener: what changed since an earlier finding was found: %w", err)
	}
	paths := map[string]bool{}
	for _, path := range changedPaths(hunks) {
		paths[path] = true
	}
	return paths, nil
}

func changedPaths(hunks []review.Hunk) []string {
	var paths []string
	for _, hunk := range hunks {
		paths = append(paths, hunk.Path)
		if hunk.OldPath != "" {
			paths = append(paths, hunk.OldPath)
		}
	}
	return paths
}

// A finding anchored to the whole change is affected by any changed file.
func restsOn(finding review.Finding, changed map[string]bool) bool {
	wholeChange := slices.ContainsFunc(anchorsOf(finding), func(a review.Anchor) bool { return a.Kind == review.AnchorChange })
	return wholeChange && len(changed) > 0 || slices.ContainsFunc(filesOf(finding), func(path string) bool { return changed[path] })
}

func filesOf(finding review.Finding) []string {
	var paths []string
	for _, anchor := range anchorsOf(finding) {
		if anchor.Path != "" {
			paths = append(paths, anchor.Path)
		}
	}
	for _, citation := range finding.Citations {
		paths = append(paths, citation.Path)
	}
	return paths
}

func anchorsOf(finding review.Finding) []review.Anchor {
	anchors := []review.Anchor{finding.Anchor}
	for _, origin := range finding.MergedFrom {
		anchors = append(anchors, origin.Anchor)
	}
	return anchors
}

func requoted(quotes []review.Quote, earlier, now review.Change) bool {
	return slices.ContainsFunc(quotes, func(quote review.Quote) bool { return quoted(quote, earlier) != quoted(quote, now) })
}

func quoted(quote review.Quote, from review.Change) string {
	if quote.Source == review.QuoteDescription {
		return from.Description
	}
	for _, issue := range from.Issues {
		if issue.Reference == quote.Reference {
			return issue.Title + "\n" + issue.Body
		}
	}
	return ""
}

// A problem left without an answer is checked at the next review. People read
// each problem in Panel's answer, so the summary says what came of it.
func (c *Convener) settleReported(ctx context.Context, r *reviewing, answered map[review.Lens]declare.Declared) {
	if len(r.reported) == 0 {
		return
	}
	log := c.logger.WithContext(ctx)
	// Taken before a confirmed problem joins the findings.
	stands := r.lastReviewStands()
	said := []string{r.told}
	for _, problem := range r.reported {
		declared, finished := answered[problem.Lens]
		answer, ok := declared.Rechecked[problem.ID]
		var came string
		switch {
		case !ok:
			came, stands = "the check did not finish. The next review tries again.", false
			log.Info("problem reported in an answer not checked", logging.Finding(problem.ID), logging.Lens(problem.Lens))
			if finished {
				// Nothing is silently lost: a re-check that did not finish is a shortfall already.
				r.shortfalls = append(r.shortfalls, review.Shortfall{Lens: problem.Lens, Reason: "a problem Panel reported in an answer got no answer from its re-check, so the next review checks it"})
			}
		case answer.Result == review.RecheckHolds:
			came, stands = "it holds. It is now a finding.", false
			// The lines may have moved since the answer.
			problem.Anchor, problem.Citations, problem.RaisedAt = review.AnchorOn(answer.Citations), answer.Citations, r.request.Change.Standing.Head
			r.findings = append(r.findings, problem)
			log.Info("problem reported in an answer confirmed: it is a finding", logging.Finding(problem.ID), logging.Lens(problem.Lens))
		default:
			came = "it does not hold: " + sentence(answer.Reason)
			r.retracted = append(r.retracted, review.Retracted{Finding: problem, Reason: answer.Reason})
			log.Info("problem reported in an answer not raised", logging.Finding(problem.ID), logging.Lens(problem.Lens), logging.Reason(answer.Reason))
		}
		said = append(said, fmt.Sprintf("While answering a question, Panel reported a new problem: %s This review checked it, and %s", sentence(problem.Substance.Problem), came))
	}
	if stands {
		said = append(said, "Nothing else changed, so the last review stands.")
	}
	r.told = strings.TrimSpace(strings.Join(said, " "))
}

func (r *reviewing) lastReviewStands() bool {
	previous := r.request.Previous
	same := func(a, b review.Finding) bool { return a.ID == b.ID }
	return r.unmoved() && changedAround(previous.Change, r.request.Change) == "" && len(r.findings) == 0 && len(r.shortfalls) == 0 &&
		slices.EqualFunc(stillOpen(r.carried), stillOpen(previous.Findings), same) && len(r.closedRisks) == len(previous.ClosedRisks)
}

func sentence(text string) string {
	return strings.TrimRight(strings.TrimSpace(text), ".") + "."
}

// Answers from an unfinished re-check are ignored.
func (c *Convener) reconcile(ctx context.Context, r *reviewing, answered map[review.Lens]declare.Declared) {
	log := c.logger.WithContext(ctx)
	for i := range r.carried {
		finding := &r.carried[i]
		if finding.Closure != nil {
			continue
		}
		lenses := raisedBy(*finding)
		var answers []review.Recheck
		rechecks := slices.Clone(finding.Rechecks)
		for _, lens := range lenses {
			answer, ok := answered[lens].Rechecked[finding.ID]
			if !ok {
				if !slices.Contains(r.applied.Lenses, lens) {
					log.Info("earlier finding stays open: a lens that raised it is turned off", logging.Finding(finding.ID), logging.Lens(lens))
				}
				continue
			}
			rechecks = append(slices.DeleteFunc(rechecks, func(before review.Recheck) bool { return before.Lens == lens }), answer)
			answers = append(answers, answer)
		}
		finding.Rechecks = rechecks
		if closure := closureFrom(answers, len(lenses), r.said(finding.ID)); closure != nil {
			closure.At = r.request.Change.Standing.Head
			finding.Closure = closure
			log.Info("earlier finding closed", logging.Finding(finding.ID), logging.Closure(closure.Cause), logging.Concurs(closure.Concurs))
		} else if finding.Answer = answerFrom(answers, r.unanswered[finding.ID]); finding.Answer != nil {
			log.Info("earlier finding still holds: the reply on it is answered", logging.Finding(finding.ID), logging.Reason(finding.Answer.Reason))
		}
		for _, lens := range lenses {
			remains, given := answered[lens].Remains[finding.ID]
			switch {
			case !given:
			case finding.Closure != nil && finding.Closure.Cause == review.ClosureWithdrawn:
				r.findings = append(r.findings, remains)
				log.Info("what remains of a withdrawn finding is raised as an advisory", logging.Finding(remains.ID), logging.Lens(lens))
			default:
				log.Info("what remains of a finding is not raised: not every lens withdrew it", logging.Finding(finding.ID), logging.Lens(lens), logging.Reason(remains.Substance.Problem))
			}
		}
	}
}

// What rests on Panel's judgement needs every lens that raised the finding:
// that it is fixed, that it is withdrawn, or that Panel concurs. The author's
// acceptance is the author's, so one lens reading it in their reply is enough.
func closureFrom(answers []review.Recheck, lenses int, replies []review.Reply) *review.Closure {
	all := func(says func(review.Recheck) bool) bool {
		return len(answers) == lenses && !slices.ContainsFunc(answers, func(a review.Recheck) bool { return !says(a) })
	}
	switch {
	case all(func(a review.Recheck) bool { return a.Result == review.RecheckFixed }):
		return &review.Closure{Cause: review.ClosureFixed, By: closedByPanel}
	case all(func(a review.Recheck) bool { return a.Result == review.RecheckWithdrawn }):
		return &review.Closure{Cause: review.ClosureWithdrawn, By: closedByPanel}
	case slices.ContainsFunc(answers, func(a review.Recheck) bool { return a.Result == review.RecheckAccepted }):
		closure := &review.Closure{Cause: review.ClosureAccepted, Concurs: all(func(a review.Recheck) bool { return a.Concurs })}
		for _, reply := range replies {
			if reply.ByAuthor {
				closure.By = reply.By
			}
		}
		return closure
	}
	return nil
}
