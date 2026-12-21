package convener

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
)

// The caller can put it right by handing in another artifact, or none.
var ErrPrevious = errors.New("convener: the previous review cannot be carried")

// What Panel cannot read is never taken as absent: a previous review that does
// not hold together fails the review before anything is spent, rather than
// letting it run as though there had been none.
func (c *Convener) carry(ctx context.Context, request Request) ([]review.Finding, error) {
	previous := request.Previous
	if previous == nil {
		return nil, nil
	}
	if err := wellFormed(*previous); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrPrevious, err)
	}
	if previous.Change.Repository != request.Change.Repository {
		return nil, fmt.Errorf("%w: it is a review of %s, not of %s", ErrPrevious, previous.Change.Repository, request.Change.Repository)
	}
	reason, err := c.relate(ctx, previous.Change.Standing, request.Change.Standing)
	if err != nil {
		return nil, err
	}
	// HLD-Deviation (a re-review examines the change since the last reviewed
	// revision): the whole change is examined, however the previous review's
	// standing relates to this one.
	c.logger.WithContext(ctx).Info("previous review carried", logging.PreviousHead(previous.Change.Standing.Head),
		logging.Reason(reason), logging.Carried(len(previous.Findings)))
	return slices.Clone(previous.Findings), nil
}

func (c *Convener) relate(ctx context.Context, earlier, now review.Standing) (string, error) {
	switch {
	case earlier.Head == now.Head && earlier.MergeBase == now.MergeBase && earlier.Target == now.Target:
		return "the change has not moved since", nil
	case earlier.Target != now.Target:
		return "it was of another target", nil
	case earlier.MergeBase != now.MergeBase:
		return "the merge base moved", nil
	}
	// A head this checkout does not hold cannot be in the change's history.
	if _, err := c.reader.Resolve(ctx, string(earlier.Head)); errors.Is(err, repository.ErrUnknownRef) {
		return "its head is not in this checkout", nil
	} else if err != nil {
		return "", fmt.Errorf("convener: the previous review's head: %w", err)
	}
	ancestor, err := c.reader.IsAncestor(ctx, earlier.Head, now.Head)
	if err != nil {
		return "", fmt.Errorf("convener: the previous review's head: %w", err)
	}
	if !ancestor {
		return "the change's history was rewritten", nil
	}
	return "the change moved on from its head", nil
}

func wellFormed(previous review.Artifact) error {
	if previous.Version != review.ArtifactVersion {
		return fmt.Errorf("it is artifact version %d, and this Panel reads version %d", previous.Version, review.ArtifactVersion)
	}
	standing := previous.Change.Standing
	if previous.Change.Repository == "" || standing.Head == "" || standing.MergeBase == "" || standing.Target == "" {
		return errors.New("it does not name the repository, head, merge base and target it reviewed")
	}
	seen := map[review.FindingID]bool{}
	claim := func(id review.FindingID) error {
		if id == "" {
			return errors.New("a finding in it has no id")
		}
		if seen[id] {
			return fmt.Errorf("%s names more than one finding in it", id)
		}
		seen[id] = true
		return nil
	}
	for _, finding := range previous.Findings {
		if err := claim(finding.ID); err != nil {
			return err
		}
		for _, origin := range finding.MergedFrom {
			if origin.ID == finding.ID {
				continue
			}
			if err := claim(origin.ID); err != nil {
				return err
			}
		}
		if err := wellFormedFinding(finding); err != nil {
			return fmt.Errorf("%s %w", finding.ID, err)
		}
	}
	return nil
}

func wellFormedFinding(finding review.Finding) error {
	switch {
	case finding.Lens == "":
		return errors.New("has no lens")
	case finding.Severity != review.SeverityBlocking && finding.Severity != review.SeverityAdvisory:
		return fmt.Errorf("has a severity Panel does not know, %q", finding.Severity)
	case len(finding.Citations) == 0 && len(finding.Quotes) == 0:
		return errors.New("rests on no evidence")
	}
	switch anchor := finding.Anchor; anchor.Kind {
	case review.AnchorLines:
		if anchor.Path == "" || anchor.StartLine < 1 || anchor.EndLine < anchor.StartLine {
			return errors.New("is anchored to lines without a path, or with a start after its end")
		}
	case review.AnchorFile:
		if anchor.Path == "" {
			return errors.New("is anchored to no path")
		}
	case review.AnchorChange:
	default:
		return fmt.Errorf("has an anchor Panel does not know, %q", finding.Anchor.Kind)
	}
	if finding.Closure == nil {
		return nil
	}
	switch finding.Closure.Cause {
	case review.ClosureFixed, review.ClosureWithdrawn, review.ClosureAccepted, review.ClosureResolvedByPerson:
		return nil
	}
	return fmt.Errorf("is closed with a cause Panel does not know, %q", finding.Closure.Cause)
}

// Every id a carried finding holds, its merged members' included, so no new
// id meets one.
func takenIDs(carried []review.Finding) []review.FindingID {
	var taken []review.FindingID
	for _, finding := range carried {
		taken = append(taken, finding.ID)
		for _, origin := range finding.MergedFrom {
			if origin.ID != finding.ID {
				taken = append(taken, origin.ID)
			}
		}
	}
	return taken
}

// A Specialist is shown what it must not raise again: findings still open,
// and those a person closed, whose issue is raised again only where its code
// changed since. One closed as fixed is shown to none, since its issue found
// again is always new.
func earlierIn(partition review.Partition, carried []review.Finding) []review.Finding {
	var shown []review.Finding
	for _, finding := range carried {
		if finding.Closure != nil && finding.Closure.Cause == review.ClosureFixed {
			continue
		}
		if finding.Anchor.Kind == review.AnchorChange || touches(partition, finding.Anchor.Path) {
			shown = append(shown, finding)
		}
	}
	return shown
}

// By file, not by lines: lines are where they stood at the earlier head, and
// the change may have moved them since.
func touches(partition review.Partition, path string) bool {
	return slices.ContainsFunc(partition.Hunks, func(hunk review.Hunk) bool { return hunk.Path == path || hunk.OldPath == path })
}

func stillOpen(carried []review.Finding) []review.Finding {
	var open []review.Finding
	for _, finding := range carried {
		if finding.Closure == nil {
			open = append(open, finding)
		}
	}
	return open
}

// Carried findings keep their place, each open one as the Synthesizer left
// it, then this review's own. Every open carried finding is in composed,
// whole or leading a merge, as intact holds.
func inOrder(carried, composed []review.Finding) []review.Finding {
	byID := map[review.FindingID]review.Finding{}
	for _, finding := range composed {
		byID[finding.ID] = finding
	}
	var findings []review.Finding
	isCarried := map[review.FindingID]bool{}
	for _, finding := range carried {
		isCarried[finding.ID] = true
		if finding.Closure == nil {
			finding = byID[finding.ID]
		}
		findings = append(findings, finding)
	}
	for _, finding := range composed {
		if !isCarried[finding.ID] {
			findings = append(findings, finding)
		}
	}
	return findings
}
