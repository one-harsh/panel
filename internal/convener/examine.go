package convener

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/persona/charter"
	"github.com/one-harsh/panel/internal/persona/kit"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules/settings"
	"github.com/one-harsh/panel/internal/tools"
	"github.com/one-harsh/panel/internal/tools/declare"
)

// A re-check has no partition, only the earlier findings it answers for.
type lensJob struct {
	partition review.Partition
	lens      review.Lens
	earlier   []declare.Earlier
	opening   []inference.Segment
	shown     []review.CodeRef
	task      string
	unready   string
}

type lensOutcome struct {
	declared   declare.Declared
	spent      spent
	notStarted string
	err        error
}

// Each partition's first lens starts ahead of the rest, which wait for its
// first answer: by then the opening they share is stored, and they reuse it
// rather than each storing it again. Every partition's first lens goes
// first, so a review waits that one turn only once.
func (c *Convener) examine(ctx context.Context, r *reviewing) error {
	plan := r.planned.Plan
	left := c.budget.TokenCap - synthesizerTokens - closingReserve(c.budget.TokenCap) - r.charged()
	rechecks, err := c.rechecks(ctx, r)
	if err != nil {
		return err
	}
	r.rechecking = len(rechecks) > 0
	var jobs [][]lensJob
	count := len(rechecks)
	for _, partition := range plan.Partitions {
		count += len(partition.Lenses)
	}
	share := 0
	if count > 0 {
		share = min(lensTokens, left/count)
	}
	for _, partition := range plan.Partitions {
		prepared, err := c.preparePartition(ctx, r, partition)
		var unready string
		switch {
		case ctx.Err() != nil:
			return fmt.Errorf("convener: %w", ctx.Err())
		case err != nil:
			unready = "its material could not be prepared: " + err.Error()
		case share <= 0:
			unready = "the budget left nothing for it"
		}
		var partitionJobs []lensJob
		for _, lens := range partition.Lenses {
			job := lensJob{partition: partition, lens: lens, unready: unready}
			if unready == "" {
				if job.task, err = prepared.Assignment(lens); err != nil {
					return fmt.Errorf("convener: %w", err)
				}
				job.opening, job.shown = prepared.Opening(), prepared.Shown()
			}
			partitionJobs = append(partitionJobs, job)
		}
		jobs = append(jobs, partitionJobs)
	}
	// With the last partition's lenses, the re-checks wait for the start of
	// their opening to be stored; with none, the first of them stores it.
	if r.rechecking {
		if len(jobs) == 0 {
			jobs = append(jobs, nil)
		}
		for i := range rechecks {
			if share <= 0 {
				rechecks[i].unready = "the budget left nothing for it"
			}
		}
		jobs[len(jobs)-1] = append(jobs[len(jobs)-1], rechecks...)
	}

	outcomes := make([][]lensOutcome, len(jobs))
	lenses := 0
	for p := range jobs {
		lenses += len(jobs[p])
	}
	r.pool = newPool(maxAtOnce, lenses)
	var wg sync.WaitGroup
	run := func(p, i int, seat *seat, answered func()) {
		defer seat.done()
		outcomes[p][i] = c.runLens(ctx, r, jobs[p][i], share, seat, answered)
	}
	stored := make([]chan struct{}, len(jobs))
	for p := range jobs {
		outcomes[p] = make([]lensOutcome, len(jobs[p]))
		stored[p] = make(chan struct{})
		if len(jobs[p]) == 0 {
			close(stored[p])
			continue
		}
		var once sync.Once
		signal := func() { once.Do(func() { close(stored[p]) }) }
		seat, err := r.pool.start(ctx)
		if err != nil {
			wg.Wait()
			return fmt.Errorf("convener: %w", err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			// A first lens that ends without answering still lets the rest
			// start; they store the opening themselves.
			defer signal()
			run(p, 0, seat, signal)
		}()
	}
	for p := range jobs {
		for i := 1; i < len(jobs[p]); i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case <-stored[p]:
				case <-ctx.Done():
					return
				}
				if seat, err := r.pool.start(ctx); err == nil {
					run(p, i, seat, nil)
				}
			}()
		}
	}
	wg.Wait()
	if ctx.Err() != nil {
		return fmt.Errorf("convener: %w", ctx.Err())
	}

	answered := map[review.Lens]declare.Declared{}
	for p := range jobs {
		for i, job := range jobs[p] {
			outcome := outcomes[p][i]
			if outcome.err != nil {
				return outcome.err
			}
			if len(job.earlier) > 0 && outcome.declared.Finished {
				answered[job.lens] = outcome.declared
			}
			r.findings = append(r.findings, outcome.declared.Findings...)
			r.retracted = append(r.retracted, outcome.declared.Retracted...)
			r.shortfalls = append(r.shortfalls, shortfallsOf(job, outcome)...)
			if outcome.spent.persona != "" {
				r.used = append(r.used, outcome.spent)
			}
		}
	}
	c.reconcile(ctx, r, answered)
	c.settleReported(ctx, r, answered)
	return nil
}

// What a lens declared before falling short still counts; only its falling
// short is listed against coverage.
func shortfallsOf(job lensJob, outcome lensOutcome) []review.Shortfall {
	var shortfalls []review.Shortfall
	if reason := cmp.Or(job.unready, outcome.notStarted, outcome.spent.result.Shortfall); !outcome.declared.Finished {
		if len(job.earlier) > 0 {
			left := "earlier findings were not re-checked, so they stay open: "
			if !slices.ContainsFunc(job.earlier, func(e declare.Earlier) bool { return !e.Reported }) {
				left = "problems Panel reported in its answers were not checked, so the next review checks them: "
			}
			reason = left + reason
		}
		shortfalls = append(shortfalls, review.Shortfall{Partition: job.partition.ID, Lens: job.lens, Hunks: job.partition.Hunks, Reason: reason})
	}
	for _, claim := range outcome.declared.Unsupported {
		shortfalls = append(shortfalls, review.Shortfall{
			Partition: job.partition.ID, Lens: job.lens,
			Reason: "a claim cited code its lens had not read", Claim: claim.Substance.Problem,
		})
	}
	return shortfalls
}

func (c *Convener) runLens(ctx context.Context, r *reviewing, job lensJob, share int, seat *seat, answered func()) lensOutcome {
	until := r.until.examining
	if job.unready != "" {
		return lensOutcome{}
	}
	// A lens that would start past the review's time examines nothing, so it
	// is not started at all.
	if !until.IsZero() && !c.now().Before(until) {
		return lensOutcome{notStarted: "the review ran out of time"}
	}
	ctx = logging.Bind(ctx, logging.Persona("specialist"), logging.Model(c.model.Name), logging.Lens(job.lens), logging.Partition(job.partition.ID))
	instructions := charter.Specialists()
	if r.rechecking {
		instructions = charter.Rechecking()
	}
	var specialist kit.Specialist
	id := reviewID(r.request.Change.Standing.Head, r.started)
	if len(job.earlier) > 0 {
		specialist = kit.NewRecheck(c.reader, r.request.Change, r.trees.Base, job.lens, id, r.taken, job.earlier, c.logger)
	} else {
		specialist = kit.NewSpecialist(c.reader, r.request.Change, r.trees.Base, job.lens, job.partition.ID, id, r.taken, r.rechecking, c.logger)
	}
	specialist.Reads.Mark(job.shown...)
	started := c.now()
	result, err := c.runner.Run(ctx, persona.Assignment{
		Persona:       "specialist",
		Lens:          job.lens,
		Partition:     job.partition.ID,
		Model:         c.model.Name,
		Charter:       instructions,
		Opening:       job.opening,
		Task:          job.task,
		OutputCeiling: c.outputCeiling,
		Effort:        c.model.Effort,
		Budget:        persona.Budget{Tokens: share, Until: until},
		Answered:      answered,
		Pool:          seat,
		KeepAlive:     c.cacheLifetime - settings.KeepAliveMargin,
	}, specialist.Box)
	if err != nil {
		return lensOutcome{err: fmt.Errorf("convener: %w", err)}
	}
	return lensOutcome{
		declared: specialist.Declarations.Declared(ctx),
		spent:    spent{persona: "specialist", lens: job.lens, partition: job.partition.ID, result: result, took: c.now().Sub(started)},
	}
}

func (c *Convener) preparePartition(ctx context.Context, r *reviewing, partition review.Partition) (opening.Prepared, error) {
	// The plan's own measure decides: a diff made again from these paths can
	// come out larger, and what the plan accepted is never refused here.
	if slices.Contains(r.planned.TooLarge, partition.ID) {
		return opening.Prepared{}, fmt.Errorf("its one block is over the %d KiB of diff a Specialist can be given", tools.MaxPartitionBytes>>10)
	}
	trees := r.trees
	// Git sees a rename only when both its paths are asked for; given the new
	// one alone, it shows a file added whole, which matches no planned hunk.
	var paths []string
	for _, hunk := range partition.Hunks {
		for _, path := range []string{hunk.Path, hunk.OldPath} {
			if path != "" && !slices.Contains(paths, path) {
				paths = append(paths, path)
			}
		}
	}
	full, err := c.reader.Diff(ctx, trees.MergeBase, trees.Head, paths, repository.DiffContext{Lines: tools.ContextLines})
	if err != nil {
		return opening.Prepared{}, err
	}
	diff, err := opening.PartitionDiff(full, partition.Hunks)
	if err != nil {
		return opening.Prepared{}, err
	}
	var excerpts []opening.Excerpt
	for _, ref := range partition.Orientation {
		excerpts = append(excerpts, c.excerpt(ctx, trees, ref))
	}
	return opening.Prepare(
		c.common(r),
		opening.Partition{Plan: partition, Diff: diff, Orientation: excerpts, Earlier: earlierIn(partition, r.carried)},
	)
}

func (c *Convener) common(r *reviewing) opening.Review {
	return opening.Review{OperatorGuidance: c.operator.Guidance, Guidance: r.gathered.guidance, Notes: r.gathered.notes, Listing: r.gathered.listing,
		Change: r.request.Change, Plan: r.planned.Plan, Mapped: len(r.surveyed.Mapped()) > 0, Since: r.since}
}

// Orientation that cannot be read is listed with the reason, never dropped.
func (c *Convener) excerpt(ctx context.Context, trees tools.Trees, ref review.CodeRef) opening.Excerpt {
	side, revision, err := trees.Resolve(ref.At)
	if err != nil {
		return opening.Excerpt{Ref: ref, Unread: err.Error()}
	}
	lines, err := tools.ReadLines(ctx, c.reader, revision, side, ref.Path)
	switch {
	case err != nil:
		return opening.Excerpt{Ref: ref, Unread: err.Error()}
	case ref.EndLine > len(lines):
		return opening.Excerpt{Ref: ref, Unread: fmt.Sprintf("%s has %d lines at %s", ref.Path, len(lines), tools.Where(side))}
	}
	return opening.Excerpt{Ref: ref, Lines: lines[ref.StartLine-1 : ref.EndLine]}
}
