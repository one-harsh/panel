package convener

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/persona/charter"
	"github.com/one-harsh/panel/internal/persona/kit"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules"
	"github.com/one-harsh/panel/internal/rules/exclusion"
	"github.com/one-harsh/panel/internal/rules/settings"
	"github.com/one-harsh/panel/internal/tools"
	"github.com/one-harsh/panel/internal/tools/declare"
)

// Allowances per assignment, so a review's budget grows with its plan.
const (
	scoutTokens       = 150_000
	lensTokens        = 150_000
	synthesizerTokens = 40_000

	// The Synthesizer answers about every finding at once, so its budget
	// grows with the findings. The growth comes only from what the Scout and
	// Specialists left of the cap.
	synthesizerTokensPerFinding = 2_000

	// Enough to keep a review moving without bursting past a provider's
	// limits on requests at once.
	maxAtOnce = 8

	// Closing turns and the turn that overshoots an allowance are charged
	// outside it, so lenses share the cap less this much. Set from how far
	// reviews have passed the cap, at most 4.3% of it.
	closingReservePercent = 5

	// Before the review's deadline, the Scout and Specialists stop examining
	// early enough for a turn already sent and the closing turns after it,
	// and the Synthesizer keeps a share of the time, as it does of tokens.
	closingTime     = 3 * time.Minute
	synthesizerTime = 2 * time.Minute

	// TODO: the Scout's share of the review's time is a first guess, from
	// replays where every review cut short by time had a Scout past 14 of 25
	// minutes; measurement settles it.
	scoutTimePercent = 40
)

// When the Scout and Specialists stop examining, and when the Synthesizer
// does; zero for a review with no time limit.
type deadlines struct {
	examining, synthesis time.Time
	// From here the Specialists lose time to the Scout, who plans before
	// any of them starts.
	planned time.Time
}

var (
	ErrNothingToReview = errors.New("convener: nothing to review")
	ErrNotPlanned      = errors.New("convener: the Scout did not plan the review")
)

type Runner interface {
	Run(ctx context.Context, assignment persona.Assignment, box persona.Toolbox) (persona.Result, error)
}

type Gate interface {
	Decide(findings []review.Finding, risks []review.RiskFlag, coverage review.Coverage) review.Verdict
}

type Request struct {
	Change       review.Change
	BaseRevision review.Revision
	Previous     *review.Artifact
	// Panel's threads as the surface holds them now, oldest first.
	Threads []Thread
	// Written on the change itself since the previous review started, and every
	// question Panel answered there, oldest first; none when the surface does
	// not read them.
	Comments     []Reply
	CommentsRead bool
	// The problems Panel has reported in answers to questions on the change.
	Reported []review.Finding
}

type Convener struct {
	runner               Runner
	gate                 Gate
	reader               repository.Reader
	model                settings.Model
	budget               settings.Budget
	cacheLifetime        time.Duration
	outputCeiling        int
	operator             rules.Operator
	repositories         settings.Repositories
	settingsInRepository string
	logger               *logging.Logger
	now                  func() time.Time
}

type Config struct {
	Runner               Runner
	Gate                 Gate
	Reader               repository.Reader
	Model                settings.Model
	Budget               settings.Budget
	CacheLifetime        time.Duration
	OutputCeiling        int
	Operator             rules.Operator
	Repositories         settings.Repositories
	SettingsInRepository string
	Logger               *logging.Logger
}

func New(config Config) *Convener {
	return &Convener{runner: config.Runner, gate: config.Gate, reader: config.Reader, model: config.Model, budget: config.Budget,
		cacheLifetime: config.CacheLifetime, outputCeiling: config.OutputCeiling, operator: config.Operator, repositories: config.Repositories, settingsInRepository: config.SettingsInRepository, logger: config.Logger, now: time.Now}
}

// Two reviews can examine the same head, so when each started tells them apart.
func reviewID(head review.Revision, started time.Time) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(string(head)+started.UTC().Format(time.RFC3339Nano))))
}

// A carried risk keeps its id, so its thread is found again. One from a record
// that has none gets one now.
func identify(risks []review.RiskFlag, reviewID string) {
	for i := range risks {
		if risks[i].Source == review.RiskFromScout && risks[i].ID == "" {
			risks[i].ID = review.RiskID(fmt.Sprintf("%s-risk-%d", reviewID[:12], i+1))
		}
	}
}

func closingReserve(tokenCap int) int {
	return tokenCap * closingReservePercent / 100
}

// Personas share inputs, never reasoning, so a stage passes on only what its
// personas declared.
type reviewing struct {
	request  Request
	started  time.Time
	until    deadlines
	trees    tools.Trees
	hunks    []review.Hunk
	applied  rules.Rules
	enabled  review.EnabledActions
	changed  ruleChanges
	found    exclusion.Found
	gathered gathered
	surveyed opening.Surveyed
	planned  declare.Planned
	pool     *pool
	// Whether this review re-checks earlier findings, which every Specialist
	// of it is told of alike.
	rechecking bool
	// What Panel itself says of a change that has not moved.
	told string

	scoping   scoping
	unchanged []review.Hunk
	// The last review's, then those that stand and those the Scout judges again.
	earlierRisks []review.RiskFlag
	carriedRisks []review.RiskFlag
	risksToJudge []review.RiskFlag
	// Of those that stand, the ones no Scout judged again.
	unjudged    []review.RiskFlag
	closedRisks []review.ClosedRisk
	// Of the closed ones, those not to be raised again, and those that may be,
	// since their lines changed.
	settledRisks, settledToJudge []review.RiskFlag
	// Of every file at the head.
	fingerprints map[string]string
	since        *opening.Since

	carried []review.Finding
	// By finding, those that count, oldest first.
	replies     map[review.FindingID][]review.Reply
	riskReplies map[review.RiskID][]review.Reply
	// By finding, the name of the last reply that counts, when Panel has not
	// answered it.
	unanswered map[review.FindingID]string
	// Risks put to the Scout again, for a reply or a comment.
	risksReplied int
	// Open findings, and earlier risks, whose thread the change's author resolved.
	resolvedByAuthor      map[review.FindingID]bool
	risksResolvedByAuthor map[review.RiskID]bool
	// Shown to every re-check, and how many were left out for who wrote them.
	comments     []review.Reply
	commentsLeft int
	// Problems Panel reported in answers that no review has checked.
	reported []review.Finding
	// Ids stay unique across the reviews of a change, so no new id meets one
	// of these.
	taken []review.FindingID

	findings   []review.Finding
	retracted  []review.Retracted
	summary    string
	shortfalls []review.Shortfall
	used       []spent
}

func (r *reviewing) charged() int {
	total := 0
	for _, s := range r.used {
		total += charged(s.result)
	}
	return total
}

// Review returns an error only when nothing was reviewed: the request has no
// base revision, its token cap or time limit leaves nothing for the review, the
// previous review it hands in cannot be carried, the repository's rules or the
// change could not be read, the Scout's model failed or answered without
// planning, or the review was cancelled. Anything else that falls short is
// recorded in the artifact.
func (c *Convener) Review(ctx context.Context, request Request) (review.Artifact, error) {
	ctx = logging.Bind(ctx, logging.Review(request.Change)...)
	r, err := c.prepare(ctx, request)
	if err != nil {
		return review.Artifact{}, err
	}
	if err := c.plan(ctx, r); err != nil {
		return review.Artifact{}, err
	}
	if err := c.answerReplies(ctx, r); err != nil {
		return review.Artifact{}, err
	}
	if err := c.examine(ctx, r); err != nil {
		return review.Artifact{}, err
	}
	if err := c.compose(ctx, r); err != nil {
		return review.Artifact{}, err
	}
	return c.decide(ctx, r), nil
}

func (c *Convener) prepare(ctx context.Context, request Request) (*reviewing, error) {
	change := request.Change
	standing := change.Standing
	r := &reviewing{request: request, started: c.now(), trees: tools.Trees{Standing: standing, Base: request.BaseRevision}}
	if request.BaseRevision == "" {
		return nil, errors.New("convener: a review needs the base revision its project's notes are read at")
	}
	if c.budget.TokenCap <= synthesizerTokens {
		return nil, fmt.Errorf("convener: a token cap of %d leaves nothing past the %d held back for the Synthesizer", c.budget.TokenCap, synthesizerTokens)
	}
	if limit := c.budget.TimeLimit; limit > 0 && limit <= closingTime+synthesizerTime {
		return nil, fmt.Errorf("convener: a time limit of %s leaves nothing past the %s held back for closing and the Synthesizer", limit, closingTime+synthesizerTime)
	}
	if limit := c.budget.TimeLimit; limit > 0 {
		end := r.started.Add(limit)
		r.until = deadlines{
			examining: end.Add(-synthesizerTime - closingTime), synthesis: end.Add(-closingTime),
			planned: r.started.Add(limit * scoutTimePercent / 100),
		}
		// A share ending at or after the Scout's own deadline would tell it
		// of minutes it does not have, so it has none.
		if !r.until.planned.Before(r.until.examining) {
			r.until.planned = time.Time{}
		}
	}

	var err error
	if r.carried, r.scoping, err = c.carry(ctx, request); err != nil {
		return nil, err
	}
	if request.Previous != nil {
		r.earlierRisks, r.closedRisks = carriedRisks(*request.Previous), slices.Clone(request.Previous.ClosedRisks)
		c.countResolvedRisks(ctx, r)
	}
	r.replies, r.riskReplies = c.countedReplies(ctx, request.Threads)
	r.unanswered = toAnswer(r.replies, request.Threads)
	r.resolvedByAuthor = resolvedByAuthor(r.carried, request.Threads)
	r.risksResolvedByAuthor = risksResolvedByAuthor(r.earlierRisks, request.Threads)
	r.comments, r.commentsLeft = c.countedComments(ctx, request.Comments)
	r.taken = takenIDs(r.carried)
	if r.applied, r.enabled, err = c.rules(ctx, request); err != nil {
		return nil, err
	}
	if request.Previous != nil {
		r.reported, r.retracted = toCheck(request.Reported, r.applied.Lenses, r.taken, request.Previous.Retracted)
	}

	hunks, err := c.reader.Hunks(ctx, standing.MergeBase, standing.Head)
	if err != nil {
		return nil, fmt.Errorf("convener: %w", err)
	}
	// A head that adds nothing to its target has no change to review, and a
	// review of nothing would read as a clean one.
	if len(hunks) == 0 {
		c.logger.WithContext(ctx).Warn("review not run: the change is empty")
		return nil, fmt.Errorf("%w: %s adds nothing to %s", ErrNothingToReview, short(standing.Head), standing.Target)
	}
	diff, err := c.reader.Diff(ctx, standing.MergeBase, standing.Head, nil, repository.DiffContext{Lines: tools.ContextLines})
	if err != nil {
		return nil, fmt.Errorf("convener: %w", err)
	}
	if r.fingerprints, err = c.reader.Fingerprints(ctx, standing.Head); err != nil {
		return nil, fmt.Errorf("convener: %w", err)
	}
	r.hunks = hunks
	if r.since, err = c.sinceEarlier(ctx, r); err != nil {
		return nil, err
	}
	if r.changed, err = c.rulesAtHead(ctx, standing.Head, changedRules(hunks, c.settingsInRepository, r.applied)); err != nil {
		return nil, err
	}
	if r.found, err = exclusion.Generated(ctx, c.reader, standing, request.BaseRevision, hunks); err != nil {
		return nil, fmt.Errorf("convener: %w", err)
	}
	var refused []review.RuleNotApplied
	r.found, refused = exclusion.Configured(r.applied, hunks, r.found)
	if len(refused) > 0 {
		c.logger.WithContext(ctx).Warn("repository exclusions not applied: the rules never skip a lens on those files", logging.Problems(len(refused)))
		r.applied.NotApplied = append(r.applied.NotApplied, refused...)
	}
	if r.scoping.since != "" {
		c.widenForNewLens(ctx, r)
	}
	if r.scoping.since == standing.Head && r.exclusionLifted() {
		r.scoping.reason = "only a file the rules no longer exclude was not examined at the last complete review"
	}
	if r.scoping.since != "" && !r.unmoved() {
		if err := c.narrow(ctx, r); err != nil {
			return nil, err
		}
	}
	if r.scoping.since == "" {
		if err := c.carryRisksIntoWhole(ctx, r); err != nil {
			return nil, err
		}
	}
	if r.gathered, err = gather(ctx, c.reader, r.trees, examinable(hunks, r.found.Excluded)); err != nil {
		return nil, fmt.Errorf("convener: %w", err)
	}
	if len(r.gathered.notApplied) > 0 {
		c.logger.WithContext(ctx).Warn("repository guidance not applied: past what a review follows", logging.Problems(len(r.gathered.notApplied)))
	}

	r.surveyed, err = opening.PrepareSurvey(opening.Survey{
		OperatorGuidance: c.operator.Guidance, Guidance: r.gathered.guidance, Notes: r.gathered.notes, Listing: r.gathered.listing, Readme: r.gathered.readme, Change: change,
		Diff: diff, Hunks: hunks, Excluded: r.found.Excluded, MarkedByChange: r.found.MarkedByChange, Unchanged: r.unchanged, Rules: r.applied, Flagged: r.changed.told(),
		CarriedRisks: r.carriedRisks, RisksToJudge: r.risksToJudge, SettledRisks: r.settledRisks, SettledToJudge: r.settledToJudge,
	})
	if err != nil {
		return nil, fmt.Errorf("convener: %w", err)
	}
	if notWhole := r.surveyed.IssuesNotWhole(); notWhole > 0 {
		c.logger.WithContext(ctx).Warn("linked issues not shown whole: past what an opening holds", logging.Problems(notWhole))
	}
	return r, nil
}

func (c *Convener) plan(ctx context.Context, r *reviewing) error {
	if r.unmoved() {
		c.keepPlan(ctx, r)
		return nil
	}
	// A plan must place a block, so with every hunk excluded by rule there is
	// no plan for the Scout to make.
	if len(r.surveyed.Hunks()) == 0 {
		c.keepUnjudged(ctx, r)
		r.planned = declare.Planned{Plan: review.Plan{Scope: review.ScopeWhole, ScopeReason: r.scoping.reason, Excluded: r.found.Excluded}, Finished: true}
		return nil
	}
	if reason := r.surveyed.Unplanned(); reason != "" {
		c.unplanned(ctx, r, reason, "the change is too large to plan")
		return nil
	}
	if len(r.surveyed.Mapped()) > 0 {
		c.logger.WithContext(ctx).Info("change too large to read whole: planning from a map", logging.Bytes(r.surveyed.DiffBytes()))
	}
	scoped := declare.Scoping{Since: r.scoping.since, Reason: r.scoping.reason, Unchanged: r.surveyed.Unchanged(), OnePartition: r.surveyed.Whole(), JudgedAgain: slices.Concat(r.risksToJudge, r.settledToJudge)}
	for _, risk := range slices.Concat(r.carriedRisks, r.settledRisks) {
		scoped.Standing = append(scoped.Standing, risk.Citations...)
	}
	scout := kit.NewScout(c.reader, r.trees, r.surveyed.Hunks(), r.surveyed.Mapped(), r.found.Excluded, r.found.MarkedByChange, r.applied, scoped, c.logger)
	started := c.now()
	result, err := c.runner.Run(logging.Bind(ctx, logging.Persona("scout"), logging.Model(c.model.Name)), persona.Assignment{
		Persona:       "scout",
		Model:         c.model.Name,
		Charter:       charter.Scout(),
		Opening:       r.surveyed.Opening(),
		Task:          r.surveyed.Assignment(),
		OutputCeiling: c.outputCeiling,
		Effort:        c.model.Effort,
		Budget:        persona.Budget{Tokens: min(scoutTokens, c.budget.TokenCap-synthesizerTokens), Until: r.until.examining, Awaited: r.until.planned},
	}, scout.Box)
	if err != nil {
		return fmt.Errorf("convener: %w", err)
	}
	r.used = append(r.used, spent{persona: "scout", result: result, took: c.now().Sub(started)})
	r.planned = scout.Planning.Planned()
	for i, risk := range r.planned.Risks {
		r.planned.Risks[i].RaisedAt = r.request.Change.Standing.Head
		if slices.ContainsFunc(r.settledToJudge, func(settled review.RiskFlag) bool { return risk.ID != "" && settled.ID == risk.ID }) {
			r.planned.Risks[i].ID, r.planned.Risks[i].RecursOf = "", risk.ID
		}
	}
	if r.planned.Finished {
		c.closeUnraised(ctx, r)
	}
	switch {
	case r.planned.Finished && r.scoping.since != "" && r.planned.Plan.Scope == review.ScopeWhole:
		c.logger.WithContext(ctx).Info("the Scout widened the plan to the whole change", logging.Scope(review.ScopeWhole), logging.Reason(r.planned.Plan.ScopeReason))
	case r.planned.Finished:
	// A Scout whose model failed leaves nothing to publish: the review fails,
	// and its caller says so.
	case !result.RanOut:
		c.logger.WithContext(ctx).Warn("review not run: the Scout did not plan it")
		return fmt.Errorf("%w: %s", ErrNotPlanned, result.Shortfall)
	default:
		c.unplanned(ctx, r, "the Scout did not plan the review ("+result.Shortfall+")", "the Scout did not plan the narrowed review")
	}
	return nil
}

// The Scout judged each of these again and did not raise it.
func (c *Convener) closeUnraised(ctx context.Context, r *reviewing) {
	for _, risk := range r.risksToJudge {
		if slices.ContainsFunc(r.planned.Risks, func(raised review.RiskFlag) bool { return raised.ID == risk.ID }) {
			continue
		}
		c.logger.WithContext(ctx).Info("earlier risk no longer stands: the Scout did not raise it again", logging.Reason(risk.Reason))
		r.closedRisks = append(r.closedRisks, review.ClosedRisk{Risk: risk, Cause: review.RiskNoLongerStands, At: r.request.Change.Standing.Head})
	}
}

// Nothing is silently lost: a risk no Scout judged again stands.
func (c *Convener) keepUnjudged(ctx context.Context, r *reviewing) {
	if len(r.risksToJudge) == 0 {
		return
	}
	c.logger.WithContext(ctx).Warn("earlier risks stand: no Scout judged them again", logging.Problems(len(r.risksToJudge)))
	r.carriedRisks, r.unjudged, r.risksToJudge = append(r.carriedRisks, r.risksToJudge...), r.risksToJudge, nil
}

// A review that exhausts its budget still publishes what it found, and so
// does one whose change is too large to plan: with no plan, that is every
// changed hunk, not examined.
func (c *Convener) unplanned(ctx context.Context, r *reviewing, reason, whyWhole string) {
	c.logger.WithContext(ctx).Warn("review not planned: every changed hunk is listed as not examined", logging.Reason(reason))
	c.keepUnjudged(ctx, r)
	r.planned = declare.Planned{Plan: review.Plan{Scope: review.ScopeWhole, ScopeReason: r.scoping.reason, Excluded: r.found.Excluded}}
	if r.scoping.since != "" {
		r.planned.Plan.ScopeReason = whyWhole + ", so every changed hunk is listed as not examined"
	}
	unplanned := slices.DeleteFunc(slices.Clone(r.hunks), func(hunk review.Hunk) bool {
		return slices.ContainsFunc(r.found.Excluded, func(e review.Exclusion) bool { return e.Hunk == hunk })
	})
	r.shortfalls = append(r.shortfalls, review.Shortfall{Hunks: unplanned, Reason: reason})
}

func (c *Convener) decide(ctx context.Context, r *reviewing) review.Artifact {
	c.reopen(ctx, r)
	c.reopenRisks(ctx, r)
	risks := slices.Concat(r.changed.risks(), r.carriedRisks, r.planned.Risks, leftOutRisks(r.planned.LeftOut), guidanceRisks(r.gathered.notApplied), acceptedRisks(r.findings))
	identify(risks, reviewID(r.request.Change.Standing.Head, r.started))
	coverage := review.Coverage{Shortfalls: r.shortfalls}
	verdict := c.gate.Decide(r.findings, risks, coverage)
	finished := c.now()
	if charged := r.charged(); charged > c.budget.TokenCap {
		c.logger.WithContext(ctx).Warn("review charged past its token cap: the closing reserve is too small", logging.Overshoot(charged-c.budget.TokenCap))
	}
	c.logger.WithContext(ctx).Info("review recorded", logging.Outcome(verdict.Outcome), logging.Duration(finished.Sub(r.started)))
	return review.Artifact{
		Version:         review.ArtifactVersion,
		Change:          r.request.Change,
		BaseRevision:    r.request.BaseRevision,
		Lenses:          r.applied.Lenses,
		Plan:            r.planned.Plan,
		Findings:        r.findings,
		Retracted:       r.retracted,
		Risks:           risks,
		ClosedRisks:     r.closedRisks,
		RulesNotApplied: append(r.applied.NotApplied, r.gathered.notApplied...),
		EnabledActions:  &r.enabled,
		Coverage:        coverage,
		Verdict:         verdict,
		Summary:         r.summary,
		Usage:           c.priced(r.used),
		Currency:        c.currency(),
		Fingerprints:    r.recordedFingerprints(),
		StartedAt:       r.started,
		FinishedAt:      finished,
	}
}

// A change cannot rewrite the rules it is reviewed under, so the repository's
// are read at the base revision; what cannot be read fails the review rather
// than letting it run as though the repository had no rules.
func (c *Convener) rules(ctx context.Context, request Request) (rules.Rules, review.EnabledActions, error) {
	content, err := c.reader.File(ctx, request.BaseRevision, rules.File)
	var repositoryRules rules.Repository
	switch {
	case errors.Is(err, repository.ErrNotFound):
	case err != nil:
		return rules.Rules{}, review.EnabledActions{}, fmt.Errorf("convener: %s at the base revision: %w", rules.File, err)
	default:
		if repositoryRules, err = rules.Parse(content); err != nil {
			c.logger.WithContext(ctx).Warn("review not run: the repository's rules cannot be read", logging.Error(err))
			return rules.Rules{}, review.EnabledActions{}, fmt.Errorf("convener: %s at the base revision: %w", rules.File, err)
		}
	}
	log := c.logger.WithContext(ctx)
	applied := rules.Merge(c.operator, repositoryRules)
	enablement := c.repositories.Enablement(request.Change.Repository)
	enabled, refused := rules.Enabled(c.operator, enablement, repositoryRules)
	applied.NotApplied = append(applied.NotApplied, refused...)
	log.Info("actions enabled for the repository", logging.EnabledActions(enablement.Guest, enabled)...)
	if len(applied.NotApplied) > 0 {
		log.Warn("repository rules not applied: the operator's rules do not admit them", logging.Problems(len(applied.NotApplied)))
	}
	return applied, enabled, nil
}

// A change that edits the repository's rules is still reviewed under the
// base revision's, but rules it leaves unreadable would fail every review once
// merged, so they block it. What Panel cannot read is never taken as absent:
// a failed read at the head fails the review, as one at the base does.
func (c *Convener) rulesAtHead(ctx context.Context, head review.Revision, changed ruleChanges) (ruleChanges, error) {
	if !slices.Contains(changed.repositoryRules, rules.File) {
		return changed, nil
	}
	content, err := c.reader.File(ctx, head, rules.File)
	switch {
	case errors.Is(err, repository.ErrNotFound):
	case errors.Is(err, repository.ErrNotAFile):
		c.logger.WithContext(ctx).Warn("repository rules unreadable at the change's head", logging.Error(err))
		changed.unreadable = fmt.Sprintf("%s is not a file at the change's head", rules.File)
	case err != nil:
		return ruleChanges{}, fmt.Errorf("convener: %s at the change's head: %w", rules.File, err)
	default:
		if _, err := rules.Parse(content); err != nil {
			c.logger.WithContext(ctx).Warn("repository rules unreadable at the change's head", logging.Error(err))
			changed.unreadable = fmt.Sprintf("%s does not parse at the change's head: %v", rules.File, err)
		}
	}
	return changed, nil
}

type ruleChanges struct {
	repositoryRules []string
	unreadable      string
	settings        []string
	reasons         []string
	named           map[string][]string
}

func changedRules(hunks []review.Hunk, settingsInRepository string, applied rules.Rules) ruleChanges {
	c := ruleChanges{named: map[string][]string{}}
	note := func(files []string, file string) []string {
		if slices.Contains(files, file) {
			return files
		}
		return append(files, file)
	}
	// Excluded hunks too: a flag is the whole change's, whatever the review's scope.
	for _, hunk := range hunks {
		for _, file := range []string{hunk.Path, hunk.OldPath} {
			if file == "" {
				continue
			}
			if file == rules.File || path.Base(file) == guidanceName {
				c.repositoryRules = note(c.repositoryRules, file)
			}
			if file == settingsInRepository {
				c.settings = note(c.settings, file)
			}
			for _, reason := range applied.Risks(file) {
				if _, seen := c.named[reason]; !seen {
					c.reasons = append(c.reasons, reason)
				}
				c.named[reason] = note(c.named[reason], file)
			}
		}
	}
	return c
}

func (c ruleChanges) risks() []review.RiskFlag {
	var risks []review.RiskFlag
	// A change cannot rewrite the rules it is reviewed under: Panel never
	// approves one that alters them.
	if len(c.repositoryRules) > 0 {
		risks = append(risks, review.RiskFlag{Source: review.RiskFromRules, Category: "repository_rules_changed",
			Reason: fmt.Sprintf("the change edits %s, which hold this repository's rules; it was reviewed under the rules it replaces, and a person approves it",
				strings.Join(c.repositoryRules, ", "))})
	}
	if c.unreadable != "" {
		risks = append(risks, review.RiskFlag{Source: review.RiskFromRules, Category: review.RulesUnreadable,
			Reason: c.unreadable + "; merged, it would fail every later review of this repository"})
	}
	if len(c.settings) > 0 {
		risks = append(risks, review.RiskFlag{Source: review.RiskFromRules, Category: "operator_settings_changed",
			Reason: fmt.Sprintf("the change edits %s, the operator's settings for this review, which only the operator sets", c.settings[0])})
	}
	for _, reason := range c.reasons {
		risks = append(risks, review.RiskFlag{Source: review.RiskFromRules, Category: "named_by_rules",
			Reason: fmt.Sprintf("the change edits %s, and %s", strings.Join(c.named[reason], ", "), reason)})
	}
	return risks
}

// The Scout is told what the rules flag so it does not raise it again, in
// Panel's words alone: the change's paths are material, never instructions.
func (c ruleChanges) told() []string {
	var told []string
	if len(c.repositoryRules) > 0 {
		told = append(told, "It edits this repository's rules.")
	}
	if len(c.settings) > 0 {
		told = append(told, "It edits the operator's settings for this review.")
	}
	// What Panel reads is data: a repository's rules could otherwise grow the
	// Scout's task without limit, one risk entry at a time.
	for i, reason := range c.reasons {
		if i == maxToldReasons {
			told = append(told, fmt.Sprintf("The rules name files for %d more reasons.", len(c.reasons)-i))
			break
		}
		told = append(told, "It edits a file "+reason+".")
	}
	return told
}

const maxToldReasons = 10

// Rules decide that a person approves a review that left out some of the
// target's guidance: which guidance counts toward the cap depends on the files
// the change touches, so its author could otherwise push guidance out.
func guidanceRisks(notApplied []review.RuleNotApplied) []review.RiskFlag {
	if len(notApplied) == 0 {
		return nil
	}
	files := make([]string, len(notApplied))
	for i, rule := range notApplied {
		files[i] = rule.File
	}
	return []review.RiskFlag{{
		Source:   review.RiskFromRules,
		Category: "guidance_left_out",
		Reason: fmt.Sprintf("the guidance in %s was left out, past what a review follows; which guidance counts depends on the files the change touches",
			strings.Join(files, ", ")),
	}}
}

// A file a rule excludes is examined by no persona, so guidance for it would
// only take room; one the change marks as generated is the Scout's to decide.
// A renamed file is guided from where it was too, so moving it out of a
// directory does not take it out from under that directory's guidance.
func examinable(hunks []review.Hunk, excluded []review.Exclusion) []string {
	var paths []string
	for _, hunk := range hunks {
		if slices.ContainsFunc(excluded, func(e review.Exclusion) bool { return e.Hunk.Path == hunk.Path }) {
			continue
		}
		for _, path := range []string{hunk.Path, hunk.OldPath} {
			if path != "" && !slices.Contains(paths, path) {
				paths = append(paths, path)
			}
		}
	}
	return paths
}

const leftOutAsGenerated = "left_out_as_generated"

func leftOutReason(path string) string { return path + " was left out of the review as generated" }

// Rules decide that a person approves a change whose own generated files
// were left out on the Scout's judgement, however the Scout put it.
func leftOutRisks(leftOut []declare.LeftOut) []review.RiskFlag {
	var risks []review.RiskFlag
	for _, file := range leftOut {
		risks = append(risks, review.RiskFlag{
			Source:   review.RiskFromRules,
			Category: leftOutAsGenerated,
			Reason: fmt.Sprintf("%s from %s, on the Scout's judgement; excluding its path in %s leaves it out by rule, unless the rules never skip a lens on it",
				leftOutReason(file.Path), file.Source, rules.File),
		})
	}
	return risks
}

// Rules decide the verdict: an author's word alone never clears the way to
// approval, so a blocking finding accepted without Panel's concurrence needs a
// person, worked out afresh at every review from the closures it carries.
func acceptedRisks(findings []review.Finding) []review.RiskFlag {
	var risks []review.RiskFlag
	for _, finding := range findings {
		closure := finding.Closure
		if closure == nil || closure.Cause != review.ClosureAccepted || closure.Concurs || finding.Severity != review.SeverityBlocking {
			continue
		}
		by := closure.By
		if by == "" {
			by = "someone"
		}
		risks = append(risks, review.RiskFlag{
			Source:   review.RiskFromRules,
			Category: "accepted_without_concurrence",
			Reason:   fmt.Sprintf("the blocking finding on %s was accepted by %s, and Panel does not agree it is harmless, so a person approves the change", placeOf(finding.Anchor), by),
			Finding:  finding.ID,
		})
	}
	return risks
}

func placeOf(anchor review.Anchor) string {
	switch {
	case anchor.Kind == review.AnchorChange:
		return "the change as a whole"
	case anchor.Kind == review.AnchorFile:
		return anchor.Path
	case anchor.StartLine == anchor.EndLine:
		return fmt.Sprintf("%s:%d", anchor.Path, anchor.StartLine)
	}
	return fmt.Sprintf("%s:%d–%d", anchor.Path, anchor.StartLine, anchor.EndLine)
}

type spent struct {
	persona   string
	lens      review.Lens
	partition review.PartitionID
	result    persona.Result
	took      time.Duration
}

func charged(result persona.Result) int {
	return result.Usage.InputTokens + result.Usage.CacheWriteTokens + result.Usage.OutputTokens
}

func (c *Convener) priced(all []spent) []review.PersonaUsage {
	usage := make([]review.PersonaUsage, 0, len(all))
	for _, s := range all {
		usage = append(usage, review.PersonaUsage{
			Persona:          s.persona,
			Lens:             s.lens,
			Partition:        s.partition,
			InputTokens:      s.result.Usage.InputTokens,
			CachedTokens:     s.result.Usage.CachedTokens,
			CacheWriteTokens: s.result.Usage.CacheWriteTokens,
			OutputTokens:     s.result.Usage.OutputTokens,
			EstimatedCost:    cost(c.model.Prices, s.result.Usage),
			DurationMillis:   s.took.Milliseconds(),
		})
	}
	return usage
}

func (c *Convener) currency() string {
	if c.model.Prices == nil {
		return ""
	}
	return cmp.Or(c.model.Prices.Currency, settings.DefaultCurrency)
}

func cost(prices *settings.Prices, usage inference.Usage) *float64 {
	if prices == nil {
		return nil
	}
	total := (float64(usage.InputTokens)*prices.Fresh + float64(usage.CacheWriteTokens)*prices.Stored +
		float64(usage.CachedTokens)*prices.Reused + float64(usage.OutputTokens)*prices.Output) / 1e6
	return &total
}

func short(revision review.Revision) string {
	if len(revision) > 12 {
		return string(revision[:12])
	}
	return string(revision)
}
