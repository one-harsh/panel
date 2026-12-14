package convener

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/persona/charter"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
	"github.com/one-harsh/panel/internal/tools/declare"
	"github.com/one-harsh/panel/internal/tools/kit"
)

type examined struct {
	findings   []review.Finding
	shortfalls []review.Shortfall
	usage      []spent
}

type lensJob struct {
	partition review.Partition
	lens      review.Lens
	prepared  opening.Prepared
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
func (c *Convener) examine(ctx context.Context, trees tools.Trees, change review.Change, gathered gathered, plan review.Plan, left int, until time.Time) (examined, error) {
	var jobs [][]lensJob
	count := 0
	for _, partition := range plan.Partitions {
		count += len(partition.Lenses)
	}
	share := 0
	if count > 0 {
		share = min(lensTokens, left/count)
	}
	for _, partition := range plan.Partitions {
		prepared, err := c.preparePartition(ctx, trees, change, gathered, plan, partition)
		var unready string
		switch {
		case ctx.Err() != nil:
			return examined{}, fmt.Errorf("convener: %w", ctx.Err())
		case err != nil:
			unready = "its material could not be prepared: " + err.Error()
		case share <= 0:
			unready = "the budget left nothing for it"
		}
		var partitionJobs []lensJob
		for _, lens := range partition.Lenses {
			partitionJobs = append(partitionJobs, lensJob{partition: partition, lens: lens, prepared: prepared, unready: unready})
		}
		jobs = append(jobs, partitionJobs)
	}

	outcomes := make([][]lensOutcome, len(jobs))
	slots := make(chan struct{}, maxAtOnce)
	var wg sync.WaitGroup
	run := func(p, i int, answered func()) {
		defer func() { <-slots }()
		outcomes[p][i] = c.runLens(ctx, trees.Base, change, jobs[p][i], share, until, answered)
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
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return examined{}, fmt.Errorf("convener: %w", ctx.Err())
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			// A first lens that ends without answering still lets the rest
			// start; they store the opening themselves.
			defer signal()
			run(p, 0, signal)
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
				select {
				case slots <- struct{}{}:
					run(p, i, nil)
				case <-ctx.Done():
				}
			}()
		}
	}
	wg.Wait()
	if ctx.Err() != nil {
		return examined{}, fmt.Errorf("convener: %w", ctx.Err())
	}

	var result examined
	for p := range jobs {
		for i, job := range jobs[p] {
			outcome := outcomes[p][i]
			if outcome.err != nil {
				return examined{}, outcome.err
			}
			result.findings = append(result.findings, outcome.declared.Findings...)
			result.shortfalls = append(result.shortfalls, shortfallsOf(job, outcome)...)
			if outcome.spent.persona != "" {
				result.usage = append(result.usage, outcome.spent)
			}
		}
	}
	return result, nil
}

// What a lens declared before falling short still counts; only its falling
// short is listed against coverage.
func shortfallsOf(job lensJob, outcome lensOutcome) []review.Shortfall {
	var shortfalls []review.Shortfall
	switch {
	case job.unready != "":
		shortfalls = append(shortfalls, review.Shortfall{Partition: job.partition.ID, Lens: job.lens, Hunks: job.partition.Hunks, Reason: job.unready})
	case outcome.notStarted != "":
		shortfalls = append(shortfalls, review.Shortfall{Partition: job.partition.ID, Lens: job.lens, Hunks: job.partition.Hunks, Reason: outcome.notStarted})
	case !outcome.declared.Finished:
		shortfalls = append(shortfalls, review.Shortfall{Partition: job.partition.ID, Lens: job.lens, Hunks: job.partition.Hunks, Reason: outcome.spent.result.Shortfall})
	}
	for _, claim := range outcome.declared.Unsupported {
		shortfalls = append(shortfalls, review.Shortfall{
			Partition: job.partition.ID, Lens: job.lens,
			Reason: "a claim cited code its lens had not read", Claim: claim.Substance.Problem,
		})
	}
	return shortfalls
}

func (c *Convener) runLens(ctx context.Context, base review.Revision, change review.Change, job lensJob, share int, until time.Time, answered func()) lensOutcome {
	if job.unready != "" {
		return lensOutcome{}
	}
	// A lens that would start past the review's time examines nothing, so it
	// is not started at all.
	if !until.IsZero() && !c.now().Before(until) {
		return lensOutcome{notStarted: "the review ran out of time"}
	}
	specialist := kit.NewSpecialist(c.reader, change, base, job.lens, job.partition.ID, c.logger)
	for _, ref := range job.prepared.Shown() {
		specialist.Reads.Mark(ref)
	}
	task, err := job.prepared.Assignment(job.lens)
	if err != nil {
		return lensOutcome{err: fmt.Errorf("convener: %w", err)}
	}
	started := c.now()
	result, err := c.runner.Run(ctx, persona.Assignment{
		Persona:         "specialist",
		Lens:            job.lens,
		Partition:       job.partition.ID,
		Model:           c.model.Name,
		Charter:         charter.Specialists(),
		Opening:         job.prepared.Opening(),
		Task:            task,
		MaxOutputTokens: lensOutputTokens,
		Effort:          c.model.Effort,
		Budget:          persona.Budget{Tokens: share, Turns: lensTurns, Until: until},
		Answered:        answered,
	}, specialist.Box)
	if err != nil {
		return lensOutcome{err: fmt.Errorf("convener: %w", err)}
	}
	return lensOutcome{
		declared: specialist.Declarations.Declared(),
		spent:    spent{persona: "specialist", lens: job.lens, partition: job.partition.ID, result: result, took: c.now().Sub(started)},
	}
}

func (c *Convener) preparePartition(ctx context.Context, trees tools.Trees, change review.Change, gathered gathered, plan review.Plan, partition review.Partition) (opening.Prepared, error) {
	var paths []string
	for _, hunk := range partition.Hunks {
		if !slices.Contains(paths, hunk.Path) {
			paths = append(paths, hunk.Path)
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
		opening.Review{OperatorGuidance: c.operator.Guidance, Guidance: gathered.guidance, Notes: gathered.notes, Listing: gathered.listing, Change: change, Plan: plan},
		opening.Partition{Plan: partition, Diff: diff, Orientation: excerpts},
	)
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
