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
)

type follower struct {
	c        *Convener
	log      *logging.BoundLogger
	head     review.Revision
	moved    map[review.Revision]sinceHead
	ancestor map[review.Revision]bool
	traced   map[[2]string][]repository.BlamedLine
}

type sinceHead struct {
	hunks []review.Hunk
	known bool
}

// Git alone places an open finding at the head. One that git cannot follow
// keeps the place where it was last true, with the revision of that place,
// and its re-check still decides whether it holds.
func (c *Convener) follow(ctx context.Context, carried []review.Finding, earlier, head review.Revision) error {
	if earlier == head {
		return nil
	}
	f := &follower{c: c, log: c.logger.WithContext(ctx), head: head, moved: map[review.Revision]sinceHead{}, ancestor: map[review.Revision]bool{}, traced: map[[2]string][]repository.BlamedLine{}}
	for i := range carried {
		finding := &carried[i]
		if finding.Closure != nil {
			continue
		}
		var err error
		from, before := cmp.Or(finding.PlacedAt, finding.RaisedAt, earlier), finding.Anchor
		if finding.Anchor, finding.PlacedAt, err = f.place(ctx, finding.ID, finding.Anchor, from, finding.PlacedAt); err != nil {
			return err
		}
		if finding.Anchor.Path != before.Path {
			f.log.Info("earlier finding's code moved to another file", logging.Finding(finding.ID))
			finding.MovedFrom = &before
		}
		finding.MergedFrom = slices.Clone(finding.MergedFrom)
		for j := range finding.MergedFrom {
			origin := &finding.MergedFrom[j]
			from := cmp.Or(origin.PlacedAt, origin.RaisedAt, earlier)
			if origin.Anchor, origin.PlacedAt, err = f.place(ctx, origin.ID, origin.Anchor, from, origin.PlacedAt); err != nil {
				return err
			}
		}
	}
	return nil
}

func (f *follower) place(ctx context.Context, id review.FindingID, anchor review.Anchor, from, placedAt review.Revision) (review.Anchor, review.Revision, error) {
	if anchor.Kind == review.AnchorChange || from == f.head {
		return anchor, placedAt, nil
	}
	moved, known, err := f.since(ctx, from)
	if err != nil {
		return anchor, placedAt, err
	}
	if !known {
		f.log.Warn("earlier finding keeps its place: the head it was placed at is not in this checkout", logging.Finding(id), logging.PreviousHead(from))
		return anchor, placedAt, nil
	}
	shifted := atHead([]review.CodeRef{{Path: anchor.Path, StartLine: anchor.StartLine, EndLine: anchor.EndLine}}, moved)[0]
	if anchor.Kind == review.AnchorFile {
		if emptied(anchor.Path, moved) {
			if _, err := f.c.reader.File(ctx, f.head, shifted.Path); errors.Is(err, repository.ErrNotFound) {
				f.log.Warn("earlier finding keeps its place: its file is gone", logging.Finding(id), logging.PreviousHead(from))
				return anchor, placedAt, nil
			} else if err != nil {
				return anchor, placedAt, fmt.Errorf("convener: the file of an earlier finding: %w", err)
			}
		}
		return review.Anchor{Kind: review.AnchorFile, Path: shifted.Path}, f.head, nil
	}
	if !rewritten(anchor, moved) {
		return review.Anchor{Kind: review.AnchorLines, Path: shifted.Path, StartLine: shifted.StartLine, EndLine: shifted.EndLine}, f.head, nil
	}
	// Blame follows lines only through the change's own history, so after a
	// force-push a moved block keeps its place rather than being traced from
	// where the two histories split.
	inHistory, err := f.inHistory(ctx, from)
	if err != nil {
		return anchor, placedAt, err
	}
	if !inHistory {
		f.log.Warn("earlier finding keeps its place: the head it was placed at is not in the change's history", logging.Finding(id), logging.PreviousHead(from))
		return anchor, placedAt, nil
	}
	candidates := []string{shifted.Path}
	for _, m := range moved {
		if !slices.Contains(candidates, m.Path) {
			candidates = append(candidates, m.Path)
		}
	}
	return f.trace(ctx, id, anchor, from, placedAt, candidates)
}

// Where most of the finding's lines went, the file it was in first on a tie;
// with half of them or fewer followed anywhere, its lines were rewritten.
func (f *follower) trace(ctx context.Context, id review.FindingID, anchor review.Anchor, from, placedAt review.Revision, candidates []string) (review.Anchor, review.Revision, error) {
	var best []int
	bestPath := ""
	for _, path := range candidates {
		lines, err := f.lines(ctx, from, path)
		if err != nil {
			return anchor, placedAt, err
		}
		var here []int
		for _, line := range lines {
			if line.OriginalPath == anchor.Path && anchor.StartLine <= line.OriginalLine && line.OriginalLine <= anchor.EndLine {
				here = append(here, line.Number)
			}
		}
		if len(here) > len(best) {
			best, bestPath = here, path
		}
	}
	if 2*len(best) <= anchor.EndLine-anchor.StartLine+1 {
		f.log.Warn("earlier finding keeps its place: git follows too few of its lines to the head", logging.Finding(id), logging.PreviousHead(from))
		return anchor, placedAt, nil
	}
	f.log.Info("earlier finding follows its moved lines", logging.Finding(id), logging.PreviousHead(from))
	return review.Anchor{Kind: review.AnchorLines, Path: bestPath, StartLine: slices.Min(best), EndLine: slices.Max(best)}, f.head, nil
}

func (f *follower) since(ctx context.Context, from review.Revision) ([]review.Hunk, bool, error) {
	if moved, asked := f.moved[from]; asked {
		return moved.hunks, moved.known, nil
	}
	hunks, known, err := f.c.between(ctx, from, f.head)
	f.moved[from] = sinceHead{hunks, known}
	return hunks, known, err
}

func (f *follower) inHistory(ctx context.Context, from review.Revision) (bool, error) {
	if ancestor, asked := f.ancestor[from]; asked {
		return ancestor, nil
	}
	ancestor, err := f.c.reader.IsAncestor(ctx, from, f.head)
	if err != nil {
		return false, fmt.Errorf("convener: whether an earlier finding's head is in the change's history: %w", err)
	}
	f.ancestor[from] = ancestor
	return ancestor, nil
}

// A path gone from the head holds none of them.
func (f *follower) lines(ctx context.Context, from review.Revision, path string) ([]repository.BlamedLine, error) {
	key := [2]string{string(from), path}
	if lines, ok := f.traced[key]; ok {
		return lines, nil
	}
	lines, err := f.c.reader.Trace(ctx, from, f.head, path)
	if err != nil && !errors.Is(err, repository.ErrNotFound) {
		return nil, fmt.Errorf("convener: where an earlier finding's lines went: %w", err)
	}
	f.traced[key] = lines
	return lines, nil
}

// A deleted file and one whose first lines were all removed read alike in
// hunks without context.
func emptied(path string, moved []review.Hunk) bool {
	return slices.ContainsFunc(moved, func(m review.Hunk) bool {
		return m.Path == path && m.OldPath == "" && m.OldStart == 1 && m.NewStart == 0 && m.NewLines == 0
	})
}

// Lines added inside the span only shift its end; any of its own lines
// removed or replaced leave git's move detection to find them.
func rewritten(anchor review.Anchor, moved []review.Hunk) bool {
	return slices.ContainsFunc(moved, func(m review.Hunk) bool {
		return cmp.Or(m.OldPath, m.Path) == anchor.Path && m.OldLines > 0 &&
			m.OldStart <= anchor.EndLine && anchor.StartLine <= m.OldStart+m.OldLines-1
	})
}
