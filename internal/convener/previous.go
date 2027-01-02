package convener

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

// The caller can put it right by handing in another artifact, or none.
var ErrPrevious = errors.New("convener: the previous review cannot be carried")

type scoping struct {
	since  review.Revision
	reason string
	// Only files the earlier review examined can have been examined there.
	earlier review.Plan
}

// What Panel cannot read is never taken as absent: a previous review that does
// not hold together fails the review before anything is spent, rather than
// letting it run as though there had been none.
func (c *Convener) carry(ctx context.Context, request Request) ([]review.Finding, scoping, error) {
	log := c.logger.WithContext(ctx)
	previous := request.Previous
	if previous == nil {
		log.Info("the whole change is examined", logging.Scope(review.ScopeWhole), logging.Reason("there is no earlier review"))
		return nil, scoping{}, nil
	}
	if err := Carriable(*previous, request.Change); err != nil {
		return nil, scoping{}, err
	}
	since, reason, err := c.relate(ctx, *previous, request.Change.Standing)
	if err != nil {
		return nil, scoping{}, err
	}
	scope := review.ScopeWhole
	if since != "" {
		scope = review.ScopeDelta
	}
	log.Info("previous review carried", logging.PreviousHead(previous.Change.Standing.Head), logging.Scope(scope),
		logging.Reason(reason), logging.Carried(len(previous.Findings)))
	carried := slices.Clone(previous.Findings)
	for i := range carried {
		// Each review decides anew which threads it reopens, answers or tells of a move.
		carried[i].Reopen, carried[i].MovedFrom, carried[i].Answer = false, nil, nil
	}
	c.countResolved(ctx, carried, request.Threads, request.Change.Standing.Head)
	if err := c.follow(ctx, carried, previous.Change.Standing.Head, request.Change.Standing.Head); err != nil {
		return nil, scoping{}, err
	}
	return carried, scoping{since: since, reason: reason, earlier: previous.Plan}, nil
}

type Resolver string

const (
	ResolverAuthor  Resolver = "author"
	ResolverPerson  Resolver = "person"
	ResolverProgram Resolver = "program"
)

// Panel opens one for a finding or for a risk, never for both.
type Thread struct {
	Finding review.FindingID
	Risk    review.RiskID
	// Empty while the thread is unresolved.
	ResolvedBy Resolver
	Name       string
	Replies    []Reply
	// The replies Panel has answered on it, by the names Panel gave them.
	Answered []string
}

type ReplyRole string

const (
	ReplyRoleAuthor ReplyRole = "author"
	ReplyRoleWriter ReplyRole = "writer"
)

type Reply struct {
	By   string
	Role ReplyRole
	Body string
	// Panel's, where the message was a question Panel answered.
	Answer string
}

// Anyone may comment on a public repository, so only replies by the
// change's author and those who can write to the repository count.
func (c *Convener) countedReplies(ctx context.Context, threads []Thread) (onFindings map[review.FindingID][]review.Reply, onRisks map[review.RiskID][]review.Reply) {
	onFindings, onRisks = map[review.FindingID][]review.Reply{}, map[review.RiskID][]review.Reply{}
	left := 0
	for _, thread := range threads {
		// A finding or a risk keeps its first thread, as when it is published.
		_, finding := onFindings[thread.Finding]
		_, risk := onRisks[thread.Risk]
		if finding || risk {
			continue
		}
		kept, others := ofAuthorAndWriters(thread.Replies)
		if thread.Risk != "" {
			onRisks[thread.Risk] = kept
		} else {
			onFindings[thread.Finding] = kept
		}
		left += others
	}
	if left > 0 {
		c.logger.WithContext(ctx).Info("replies on Panel's threads not read: their writers are neither the change's author nor able to write to the repository", logging.Problems(left))
	}
	return onFindings, onRisks
}

func (c *Convener) countedComments(ctx context.Context, comments []Reply) ([]review.Reply, int) {
	kept, left := ofAuthorAndWriters(slices.DeleteFunc(slices.Clone(comments), onlyCommand))
	if left > 0 {
		c.logger.WithContext(ctx).Info("comments on the change not read: their writers are neither the change's author nor able to write to the repository", logging.Problems(left))
	}
	return kept, left
}

// Asking for a review, as /panel does, gives a re-check nothing to weigh.
func onlyCommand(comment Reply) bool {
	words := strings.Fields(comment.Body)
	return len(words) == 1 && strings.HasPrefix(words[0], "/")
}

func ofAuthorAndWriters(replies []Reply) (kept []review.Reply, left int) {
	for _, reply := range replies {
		if reply.Role != ReplyRoleAuthor && reply.Role != ReplyRoleWriter {
			left++
			continue
		}
		kept = append(kept, review.Reply{By: reply.By, ByAuthor: reply.Role == ReplyRoleAuthor, Body: reply.Body, Answer: reply.Answer})
	}
	return kept, left
}

// The author's word does not vouch for the author's change, so only another
// person's resolution closes a finding.
func (c *Convener) countResolved(ctx context.Context, carried []review.Finding, threads []Thread, head review.Revision) {
	log := c.logger.WithContext(ctx)
	for i := range carried {
		finding := &carried[i]
		// A finding keeps its first thread, as when it is published.
		at := slices.IndexFunc(threads, func(thread Thread) bool { return thread.Finding == finding.ID })
		if finding.Closure != nil || at < 0 || threads[at].ResolvedBy == "" {
			continue
		}
		if threads[at].ResolvedBy != ResolverPerson {
			log.Info("earlier finding stays open: its thread was not resolved by a person other than the author",
				logging.Finding(finding.ID), logging.ResolvedBy(string(threads[at].ResolvedBy)))
			continue
		}
		finding.Closure = &review.Closure{Cause: review.ClosureResolvedByPerson, By: threads[at].Name, At: head}
		log.Info("earlier finding closed: a person other than the author resolved its thread", logging.Finding(finding.ID))
	}
}

// A thread a program resolved is never reopened: host policy stays the host's.
func resolvedByAuthor(carried []review.Finding, threads []Thread) map[review.FindingID]bool {
	resolved := map[review.FindingID]bool{}
	for _, finding := range stillOpen(carried) {
		// A finding keeps its first thread, as when it is published.
		at := slices.IndexFunc(threads, func(thread Thread) bool { return thread.Finding == finding.ID })
		if at >= 0 && threads[at].ResolvedBy == ResolverAuthor {
			resolved[finding.ID] = true
		}
	}
	return resolved
}

// The author resolving a thread settles nothing, so a finding that still holds
// has its thread reopened. Over an unmoved change a re-check could only find
// that it holds, so none is needed.
func (c *Convener) reopen(ctx context.Context, r *reviewing) {
	log, head := c.logger.WithContext(ctx), r.request.Change.Standing.Head
	for i := range r.findings {
		finding := &r.findings[i]
		if finding.Closure != nil || !r.resolvedByAuthor[finding.ID] {
			continue
		}
		held := slices.ContainsFunc(finding.Rechecks, func(recheck review.Recheck) bool {
			return recheck.At == head && recheck.Result == review.RecheckHolds
		})
		if !held && !r.unmoved() {
			log.Info("earlier finding's thread stays resolved: no re-check at this head found that it holds", logging.Finding(finding.ID))
			continue
		}
		finding.Reopen = true
		log.Info("earlier finding's thread is reopened: its author resolved it, and it still holds", logging.Finding(finding.ID))
	}
}

// Each review decides anew which threads it reopens and answers. A risk recorded
// with no head it was raised at has its lines unchanged since the last review at
// least.
func carriedRisks(previous review.Artifact) []review.RiskFlag {
	risks := slices.Clone(previous.Risks)
	for i := range risks {
		risks[i].Reopen, risks[i].Answer = "", nil
		if risks[i].Source == review.RiskFromScout && risks[i].RaisedAt == "" {
			risks[i].RaisedAt = previous.Change.Standing.Head
		}
	}
	return risks
}

func risksResolvedByAuthor(risks []review.RiskFlag, threads []Thread) map[review.RiskID]bool {
	resolved := map[review.RiskID]bool{}
	for _, risk := range risks {
		// A risk keeps its first thread, as when it is published.
		at := slices.IndexFunc(threads, func(thread Thread) bool { return risk.ID != "" && thread.Risk == risk.ID })
		if at >= 0 && threads[at].ResolvedBy == ResolverAuthor {
			resolved[risk.ID] = true
		}
	}
	return resolved
}

// The author resolving a risk's thread settles nothing, so one that still
// stands has its thread reopened. One no Scout judged again is not known to.
func (c *Convener) reopenRisks(ctx context.Context, r *reviewing) {
	log := c.logger.WithContext(ctx)
	for i := range r.carriedRisks {
		risk := &r.carriedRisks[i]
		switch {
		case !r.risksResolvedByAuthor[risk.ID]:
		case slices.ContainsFunc(r.unjudged, func(unjudged review.RiskFlag) bool { return unjudged.ID == risk.ID }):
			log.Info("earlier risk's thread stays resolved: no Scout judged it again", logging.Reason(risk.Reason))
		default:
			risk.Reopen = review.RiskReopenUnchanged
			log.Info("earlier risk's thread is reopened: its author resolved it, and its lines are unchanged", logging.Reason(risk.Reason))
		}
	}
	for i := range r.planned.Risks {
		if risk := &r.planned.Risks[i]; risk.ID != "" && r.risksResolvedByAuthor[risk.ID] {
			risk.Reopen = review.RiskReopenRaisedAgain
			log.Info("earlier risk's thread is reopened: its author resolved it, and the Scout raised it again", logging.Reason(risk.Reason))
		}
	}
}

// The author's word settles nothing, so only another person's resolution counts.
func (c *Convener) countResolvedRisks(ctx context.Context, r *reviewing) {
	log := c.logger.WithContext(ctx)
	var open []review.RiskFlag
	for _, risk := range r.earlierRisks {
		// A risk keeps its first thread, as when it is published.
		at := slices.IndexFunc(r.request.Threads, func(thread Thread) bool { return risk.ID != "" && thread.Risk == risk.ID })
		if at < 0 || r.request.Threads[at].ResolvedBy != ResolverPerson {
			open = append(open, risk)
			continue
		}
		log.Info("earlier risk settled: a person other than the author resolved its thread", logging.Reason(risk.Reason))
		r.closedRisks = append(r.closedRisks, review.ClosedRisk{Risk: risk, Cause: review.RiskResolvedByPerson, By: r.request.Threads[at].Name, At: r.request.Change.Standing.Head})
	}
	r.earlierRisks = open
}

// Which closed risks are not to be raised again while their lines are
// unchanged. One raised again since is known by the risk that did.
func (r *reviewing) settled() []*review.ClosedRisk {
	var settled []*review.ClosedRisk
	for i, closed := range r.closedRisks {
		again := func(risk review.RiskFlag) bool { return risk.RecursOf == closed.Risk.ID }
		if closed.Cause != review.RiskNoLongerStands && !slices.ContainsFunc(r.earlierRisks, again) &&
			!slices.ContainsFunc(r.closedRisks, func(other review.ClosedRisk) bool { return again(other.Risk) }) {
			settled = append(settled, &r.closedRisks[i])
		}
	}
	return settled
}

// Exported so a front end can check a record it read from a surface: an unusable
// record there means a full review, while here it is an error.
func Carriable(previous review.Artifact, change review.Change) error {
	if err := wellFormed(previous); err != nil {
		return fmt.Errorf("%w: %w", ErrPrevious, err)
	}
	if previous.Change.Repository != change.Repository {
		return fmt.Errorf("%w: it is a review of %s, not of %s", ErrPrevious, previous.Change.Repository, change.Repository)
	}
	return nil
}

// A re-review examines anew only what changed since the last complete review,
// and the whole change whenever that cannot be told apart from the rest.
func (c *Convener) relate(ctx context.Context, previous review.Artifact, now review.Standing) (review.Revision, string, error) {
	earlier := previous.Change.Standing
	switch {
	case !complete(previous):
		return "", "the earlier review was not complete", nil
	case earlier == now:
		return now.Head, "the change has not moved since the last complete review", nil
	case earlier.Target != now.Target:
		return "", "the earlier review was of another target", nil
	case earlier.MergeBase != now.MergeBase:
		return "", "the merge base moved since the earlier review", nil
	}
	// A head this checkout does not hold cannot be in the change's history.
	if _, err := c.reader.Resolve(ctx, string(earlier.Head)); errors.Is(err, repository.ErrUnknownRef) {
		return "", "the earlier review's head is not in this checkout", nil
	} else if err != nil {
		return "", "", fmt.Errorf("convener: the previous review's head: %w", err)
	}
	ancestor, err := c.reader.IsAncestor(ctx, earlier.Head, now.Head)
	if err != nil {
		return "", "", fmt.Errorf("convener: the previous review's head: %w", err)
	}
	if !ancestor {
		return "", "the change's history was rewritten since the earlier review", nil
	}
	return earlier.Head, fmt.Sprintf("the last complete review, at %s, examined what is unchanged since", short(earlier.Head)), nil
}

// Nothing is silently lost: a review that fell short, or whose verdict Panel
// cannot read, examined too little to stand for any part of this one.
func complete(previous review.Artifact) bool {
	switch previous.Verdict.Outcome {
	case review.OutcomeBlocked, review.OutcomeNeedsPerson, review.OutcomeApprovableWithAdvisories, review.OutcomeApprovableClean:
	default:
		return false
	}
	return !slices.Contains(previous.Verdict.Holds, review.OutcomeIncomplete) && len(previous.Coverage.Shortfalls) == 0
}

// Nothing is silently lost: a hunk leaves the scope only when the earlier
// review examined its file and nothing since reaches its lines; any doubt
// keeps it in.
func (c *Convener) narrow(ctx context.Context, r *reviewing) error {
	log := c.logger.WithContext(ctx)
	moved, err := c.reader.Hunks(ctx, r.scoping.since, r.request.Change.Standing.Head)
	if err != nil {
		return fmt.Errorf("convener: what changed since the earlier review: %w", err)
	}
	examined := examinedIn(r.scoping.earlier)
	var unchanged []review.Hunk
	fresh := 0
	for _, hunk := range r.hunks {
		switch {
		case slices.ContainsFunc(r.found.Excluded, func(e review.Exclusion) bool { return e.Hunk == hunk }):
		case examined[hunk.Path] && !touched(hunk, moved):
			unchanged = append(unchanged, hunk)
		default:
			fresh++
		}
	}
	if fresh == 0 {
		// TODO: a delta scope with nothing left to examine anew would plan no
		// partition, which the plan does not allow; the whole change is
		// examined until the HLD says what such a re-review examines.
		r.scoping = scoping{reason: "nothing changed since the earlier review is left to examine"}
		log.Info("the whole change is examined", logging.Scope(review.ScopeWhole), logging.Reason(r.scoping.reason))
		return nil
	}
	r.unchanged = unchanged
	c.carryRisks(ctx, r, hunksOf(r.scoping.earlier), moved, nil)
	log.Info("plan narrowed to what changed since the earlier review", logging.Scope(review.ScopeDelta),
		logging.PreviousHead(r.scoping.since), logging.Unchanged(len(unchanged)))
	return nil
}

// The heads of a review of the whole change and of the one before it may share
// no history, and the merge base may have moved. A file that cannot be compared
// by its lines counts as changed throughout, unless its fingerprint says it is
// the same.
func (c *Convener) carryRisksIntoWhole(ctx context.Context, r *reviewing) error {
	cited, earlier := map[string]bool{}, slices.Clone(r.earlierRisks)
	for _, closed := range r.settled() {
		earlier = append(earlier, closed.Risk)
	}
	for _, risk := range earlier {
		for _, ref := range risk.Citations {
			cited[ref.Path] = true
		}
	}
	if len(cited) == 0 {
		return nil
	}
	before, now := r.request.Previous.Change.Standing, r.request.Change.Standing
	moved, held, err := c.movedBetween(ctx, before.Head, now.Head)
	if err != nil {
		return err
	}
	if !held {
		changed, recorded := r.changedByFingerprint(before.Head)
		if !recorded {
			changed = cited
		}
		moved = wholeFiles(changed)
	}
	var atBase []review.Hunk
	if before.MergeBase != now.MergeBase {
		if atBase, held, err = c.movedBetween(ctx, before.MergeBase, now.MergeBase); err != nil {
			return err
		}
		if !held {
			atBase = wholeFiles(cited)
		}
	}
	c.carryRisks(ctx, r, hunksOf(r.request.Previous.Plan), moved, atBase)
	return nil
}

func (c *Convener) movedBetween(ctx context.Context, from, to review.Revision) (moved []review.Hunk, held bool, err error) {
	if _, err := c.reader.Resolve(ctx, string(from)); errors.Is(err, repository.ErrUnknownRef) {
		return nil, false, nil
	} else if err != nil {
		return nil, false, fmt.Errorf("convener: what the previous review stood on: %w", err)
	}
	if moved, err = c.reader.Hunks(ctx, from, to); err != nil {
		return nil, false, fmt.Errorf("convener: what changed since the earlier review: %w", err)
	}
	return moved, true, nil
}

func wholeFiles(paths map[string]bool) []review.Hunk {
	var hunks []review.Hunk
	for path := range paths {
		hunks = append(hunks, review.Hunk{Path: path})
	}
	return hunks
}

// A risk the Scout raised stands while what it concerns is unchanged; one whose
// lines changed is judged again, and so is one the change no longer reaches, as
// when the target has taken it in.
func (c *Convener) carryRisks(ctx context.Context, r *reviewing, examined, moved, atBase []review.Hunk) {
	log := c.logger.WithContext(ctx)
	before, baseBefore := reversed(moved), reversed(atBase)
	carried := func(risk review.RiskFlag) (now review.RiskFlag, unchanged bool) {
		concerned := concernedBy(risk, examined)
		changed := len(concerned) == 0 || slices.ContainsFunc(concerned, func(h review.Hunk) bool { return touched(h, before) })
		changed = changed || slices.ContainsFunc(risk.Citations, func(ref review.CodeRef) bool {
			return ref.At == review.SideMergeBase && touched(linesOf(ref), baseBefore)
		})
		risk.Citations = following(following(risk.Citations, "", moved), review.SideMergeBase, atBase)
		if r.scoping.since == "" {
			changed = changed || slices.ContainsFunc(risk.Citations, func(ref review.CodeRef) bool { return len(tools.Cited(ref, r.hunks)) == 0 })
		}
		return risk, !changed
	}
	for _, risk := range r.earlierRisks {
		if risk.Source != review.RiskFromScout {
			continue
		}
		if now, unchanged := carried(risk); unchanged {
			log.Info("earlier risk stands: its lines are unchanged since", logging.Reason(risk.Reason))
			r.carriedRisks = append(r.carriedRisks, now)
		} else {
			log.Info("earlier risk is judged again: its lines changed since", logging.Reason(risk.Reason))
			r.risksToJudge = append(r.risksToJudge, now)
		}
	}
	for _, closed := range r.settled() {
		now, unchanged := carried(closed.Risk)
		closed.Risk = now
		if unchanged {
			r.settledRisks = append(r.settledRisks, now)
		} else {
			log.Info("a settled risk may be raised again: its lines changed since", logging.Reason(now.Reason))
			r.settledToJudge = append(r.settledToJudge, now)
		}
	}
}

// The lines at the head that a risk concerns; for lines the change removed, the
// hunks that removed them.
func concernedBy(risk review.RiskFlag, hunks []review.Hunk) []review.Hunk {
	var concerned []review.Hunk
	for _, ref := range risk.Citations {
		if ref.At == review.SideMergeBase {
			concerned = append(concerned, tools.Cited(ref, hunks)...)
			continue
		}
		concerned = append(concerned, linesOf(ref))
	}
	return concerned
}

func hunksOf(plan review.Plan) []review.Hunk {
	hunks := slices.Clone(plan.ExaminedEarlier)
	for _, partition := range plan.Partitions {
		hunks = append(hunks, partition.Hunks...)
	}
	for _, exclusion := range plan.Excluded {
		hunks = append(hunks, exclusion.Hunk)
	}
	return hunks
}

// Earlier citations are at the earlier head, so they are compared with the old
// side of what moved. A file renamed since counts as touched throughout.
func reversed(moved []review.Hunk) []review.Hunk {
	before := make([]review.Hunk, len(moved))
	for i, m := range moved {
		before[i] = review.Hunk{Path: m.Path, OldStart: m.NewStart, OldLines: m.NewLines, NewStart: m.OldStart, NewLines: m.OldLines}
		if m.OldPath != "" {
			before[i] = review.Hunk{Path: m.OldPath}
		}
	}
	return before
}

// Lines added or removed above a citation shift it.
func following(citations []review.CodeRef, side review.Side, moved []review.Hunk) []review.CodeRef {
	now := slices.Clone(citations)
	for i, ref := range citations {
		if ref.At != side {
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

func examinedIn(plan review.Plan) map[string]bool {
	examined := map[string]bool{}
	for _, partition := range plan.Partitions {
		for _, hunk := range partition.Hunks {
			examined[hunk.Path] = true
		}
	}
	for _, hunk := range plan.ExaminedEarlier {
		examined[hunk.Path] = true
	}
	for _, exclusion := range plan.Excluded {
		delete(examined, exclusion.Hunk.Path)
	}
	return examined
}

// Both diffs end at the head, so a hunk is unchanged since the earlier head
// when no hunk between the two heads reaches its lines there. A file that
// changed without a changed line on either side counts as touched.
func touched(hunk review.Hunk, moved []review.Hunk) bool {
	for _, m := range moved {
		if m.Path != hunk.Path {
			continue
		}
		if lineless(m) || lineless(hunk) {
			return true
		}
		first, last := headSpan(hunk)
		movedFirst, movedLast := headSpan(m)
		if first <= movedLast && movedFirst <= last {
			return true
		}
	}
	return false
}

// A hunk with no lines at the head sits between two of them, and touches both.
func headSpan(hunk review.Hunk) (int, int) {
	if hunk.NewLines == 0 {
		return hunk.NewStart, hunk.NewStart + 1
	}
	return hunk.NewStart, hunk.NewStart + hunk.NewLines - 1
}

func lineless(hunk review.Hunk) bool {
	return hunk.OldStart == 0 && hunk.OldLines == 0 && hunk.NewStart == 0 && hunk.NewLines == 0
}

func wellFormed(previous review.Artifact) error {
	if previous.Version != review.ArtifactVersion {
		return fmt.Errorf("it is artifact version %d, and this Panel reads version %d", previous.Version, review.ArtifactVersion)
	}
	standing := previous.Change.Standing
	if previous.Change.Repository == "" || standing.Head == "" || standing.MergeBase == "" || standing.Target == "" {
		return errors.New("it does not name the repository, head, merge base and target it reviewed")
	}
	if !fullCommitID.MatchString(string(standing.Head)) {
		return fmt.Errorf("its head is %q, which is not a full commit id", standing.Head)
	}
	if recorded := previous.Fingerprints; recorded != nil {
		for path, file := range recorded.Files {
			if file.Since < 0 || file.Since >= len(recorded.Reviewed) {
				return fmt.Errorf("its fingerprint of %s is since review %d, and it lists %d", path, file.Since, len(recorded.Reviewed))
			}
		}
	}
	for _, risk := range previous.Risks {
		if risk.Source == review.RiskFromScout && !citesLines(risk) {
			return fmt.Errorf("the risk %q in it does not cite the lines it concerns", risk.Reason)
		}
		// Only a Scout's risk gets a thread, so only it may carry an id.
		if risk.Source != review.RiskFromScout && risk.ID != "" {
			return fmt.Errorf("the risk %q in it has an id, which only a Scout's risk carries", risk.Reason)
		}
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

func citesLines(risk review.RiskFlag) bool {
	return len(risk.Citations) > 0 && !slices.ContainsFunc(risk.Citations, func(ref review.CodeRef) bool {
		return ref.Path == "" || ref.StartLine < 1 || ref.EndLine < ref.StartLine || ref.At != "" && ref.At != review.SideMergeBase
	})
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
	// These revisions are passed to git, so only full commit ids are accepted.
	for _, at := range recordedAt(finding) {
		if !fullCommitID.MatchString(string(at)) {
			return fmt.Errorf("was raised, placed or re-checked at %q, which is not a full commit id", at)
		}
	}
	for _, recheck := range finding.Rechecks {
		if recheck.Lens == "" || !slices.Contains(recheckResults, recheck.Result) {
			return fmt.Errorf("has a re-check Panel does not know, %q by %q", recheck.Result, recheck.Lens)
		}
	}
	if finding.Closure == nil {
		return nil
	}
	switch finding.Closure.Cause {
	case review.ClosureFixed, review.ClosureWithdrawn, review.ClosureAccepted, review.ClosureResolvedByPerson:
	default:
		return fmt.Errorf("is closed with a cause Panel does not know, %q", finding.Closure.Cause)
	}
	// The heads of a closure are published as revisions, so one that is not a
	// full commit id would fail the review only once it was spent.
	for _, at := range []review.Revision{finding.Closure.At, finding.Closure.FoundAgain} {
		if at != "" && !fullCommitID.MatchString(string(at)) {
			return fmt.Errorf("is closed or found again at %q, which is not a full commit id", at)
		}
	}
	return nil
}

var recheckResults = []review.RecheckResult{review.RecheckHolds, review.RecheckFixed, review.RecheckWithdrawn, review.RecheckAccepted}

func recordedAt(finding review.Finding) []review.Revision {
	var heads []review.Revision
	for _, origin := range append(slices.Clone(finding.MergedFrom), review.Origin{RaisedAt: finding.RaisedAt, PlacedAt: finding.PlacedAt}) {
		for _, at := range []review.Revision{origin.RaisedAt, origin.PlacedAt} {
			if at != "" {
				heads = append(heads, at)
			}
		}
	}
	for _, recheck := range finding.Rechecks {
		heads = append(heads, recheck.At)
	}
	return heads
}

var fullCommitID = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// Each problem is checked once: one confirmed is a finding, and one rejected is
// kept among the retracted for as long as its answer stands. A lens turned off
// checks none.
func toCheck(reported []review.Finding, lenses []review.Lens, taken []review.FindingID, retracted []review.Retracted) (left []review.Finding, rejected []review.Retracted) {
	for _, problem := range reported {
		at := slices.IndexFunc(retracted, func(each review.Retracted) bool { return each.ID == problem.ID })
		switch {
		case at >= 0:
			rejected = append(rejected, retracted[at])
		case !slices.Contains(taken, problem.ID) && slices.Contains(lenses, problem.Lens):
			left = append(left, problem)
		}
	}
	return left, rejected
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
// and those closed other than as fixed, whose issue is raised again only where
// its code changed since. A withdrawn finding's issue is also raised again
// where the code its withdrawal rests on changed, or new code brings it about.
// One closed as fixed is shown to none, since its issue found again is always
// new. A merged finding is shown wherever any of its members points, since its
// issue can be found again from each of those places.
func earlierIn(partition review.Partition, carried []review.Finding) []review.Finding {
	var shown []review.Finding
	for _, finding := range carried {
		if finding.Closure != nil && finding.Closure.Cause == review.ClosureFixed {
			continue
		}
		here := slices.ContainsFunc(anchorsOf(finding), func(anchor review.Anchor) bool {
			return anchor.Kind == review.AnchorChange || touches(partition, anchor.Path)
		})
		if here || touchesWithdrawal(partition, finding) {
			shown = append(shown, finding)
		}
	}
	return shown
}

func touchesWithdrawal(partition review.Partition, finding review.Finding) bool {
	if finding.Closure == nil || finding.Closure.Cause != review.ClosureWithdrawn {
		return false
	}
	return slices.ContainsFunc(finding.Rechecks, func(recheck review.Recheck) bool {
		return recheck.Result == review.RecheckWithdrawn &&
			slices.ContainsFunc(recheck.Citations, func(cited review.CodeRef) bool { return touches(partition, cited.Path) })
	})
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

func alreadyClosed(carried []review.Finding) []review.Finding {
	return slices.DeleteFunc(slices.Clone(carried), func(finding review.Finding) bool { return finding.Closure == nil })
}

// Carried findings keep their place, each open one as the Synthesizer left
// it, then this review's own. Intact holds every open carried finding to be
// in composed, whole or leading a merge; one missing all the same is kept as
// it was carried, never dropped or emptied.
func inOrder(carried, composed []review.Finding) []review.Finding {
	byID := map[review.FindingID]review.Finding{}
	for _, finding := range composed {
		byID[finding.ID] = finding
	}
	var findings []review.Finding
	isCarried := map[review.FindingID]bool{}
	for _, finding := range carried {
		isCarried[finding.ID] = true
		if composedOne, ok := byID[finding.ID]; ok && finding.Closure == nil {
			finding = composedOne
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
