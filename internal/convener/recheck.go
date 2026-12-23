package convener

import (
	"context"
	"fmt"
	"slices"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/review"
)

// One job for each lens that raised a finding still open, covering all of
// them. A lens since turned off has none, so what it raised stays open for a
// person to resolve.
func (c *Convener) rechecks(ctx context.Context, r *reviewing) ([]lensJob, error) {
	open := stillOpen(r.carried)
	if len(open) == 0 {
		return nil, nil
	}
	var jobs []lensJob
	for _, lens := range r.applied.Lenses {
		job := lensJob{lens: lens}
		for _, finding := range open {
			if slices.Contains(raisedBy(finding), lens) {
				job.earlier = append(job.earlier, finding)
			}
		}
		if len(job.earlier) == 0 {
			continue
		}
		prepared, err := opening.PrepareRecheck(c.common(r), lens, job.earlier)
		if err != nil {
			return nil, fmt.Errorf("convener: %w", err)
		}
		job.opening, job.shown, job.task = prepared.Opening(), prepared.Shown(), prepared.Assignment()
		jobs = append(jobs, job)
	}
	c.logger.WithContext(ctx).Info("earlier findings to re-check", logging.Carried(len(open)), logging.Rechecks(len(jobs)))
	return jobs, nil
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

// A re-check that fell short answers for nothing: falling short is never a
// reason to close.
func (c *Convener) reconcile(ctx context.Context, r *reviewing, answered map[review.Lens]map[review.FindingID]review.Recheck) {
	log := c.logger.WithContext(ctx)
	for i := range r.carried {
		finding := &r.carried[i]
		if finding.Closure != nil {
			continue
		}
		rechecks := slices.Clone(finding.Rechecks)
		for _, lens := range raisedBy(*finding) {
			answer, ok := answered[lens][finding.ID]
			if !ok {
				if !slices.Contains(r.applied.Lenses, lens) {
					log.Info("earlier finding stays open: a lens that raised it is turned off", logging.Finding(finding.ID), logging.Lens(lens))
				}
				continue
			}
			rechecks = append(slices.DeleteFunc(rechecks, func(before review.Recheck) bool { return before.Lens == lens }), answer)
		}
		finding.Rechecks = rechecks
	}
}
