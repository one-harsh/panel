package convener

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/persona/charter"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules"
	"github.com/one-harsh/panel/internal/rules/exclusion"
	"github.com/one-harsh/panel/internal/rules/settings"
	"github.com/one-harsh/panel/internal/tools"
	"github.com/one-harsh/panel/internal/tools/declare"
	"github.com/one-harsh/panel/internal/tools/kit"
)

// Allowances per assignment, so a review's budget grows with its plan.
const (
	scoutTokens, scoutTurns             = 150_000, 16
	lensTokens, lensTurns               = 100_000, 12
	synthesizerTokens, synthesizerTurns = 40_000, 4

	scoutOutputTokens       = 16_000
	lensOutputTokens        = 16_000
	synthesizerOutputTokens = 8_000

	// The Synthesizer answers about every finding at once, and a fixed limit
	// cut off its reply to 21 of them, so its reply and its budget grow with
	// the findings: the reply by well over the most a model has written for
	// one, the budget by enough for two full replies. The growth comes only
	// from what the Scout and Specialists left of the cap.
	synthesizerTokensPerFinding = 2_000
	synthesizerOutputPerFinding = 800
	// No more than a provider takes for one reply.
	synthesizerOutputCeiling = 32_000

	// Enough to keep a review moving without bursting past a provider's
	// limits on requests at once.
	maxAtOnce = 8

	// Before the review's deadline, the Scout and Specialists stop examining
	// early enough for a turn already sent and the closing turns after it,
	// and the Synthesizer keeps a share of the time, as it does of tokens.
	closingTime     = 3 * time.Minute
	synthesizerTime = 2 * time.Minute
)

// When the Scout and Specialists stop examining, and when the Synthesizer
// does; zero for a review with no time limit.
type deadlines struct {
	examining, synthesis time.Time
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
}

type Convener struct {
	runner   Runner
	gate     Gate
	reader   repository.Reader
	model    settings.Model
	budget   settings.Budget
	operator rules.Operator
	logger   *logging.Logger
	now      func() time.Time
}

func New(runner Runner, gate Gate, reader repository.Reader, model settings.Model, budget settings.Budget, operator rules.Operator, logger *logging.Logger) *Convener {
	return &Convener{runner: runner, gate: gate, reader: reader, model: model, budget: budget, operator: operator, logger: logger, now: time.Now}
}

// Review returns an error only when nothing was reviewed: the request has no
// base revision, its token cap or time limit leaves nothing for the review, the
// repository's rules or the change could not be read, the change is too large
// to read whole or was never planned, or the review was cancelled. Anything
// that falls short after the plan is recorded in the artifact instead.
func (c *Convener) Review(ctx context.Context, request Request) (review.Artifact, error) {
	change := request.Change
	standing := change.Standing
	ctx = logging.Bind(ctx, logging.Review(change)...)
	started := c.now()
	if request.BaseRevision == "" {
		return review.Artifact{}, errors.New("convener: a review needs the base revision its project's notes are read at")
	}
	if c.budget.TokenCap <= synthesizerTokens {
		return review.Artifact{}, fmt.Errorf("convener: a token cap of %d leaves nothing past the %d held back for the Synthesizer", c.budget.TokenCap, synthesizerTokens)
	}
	if limit := c.budget.TimeLimit; limit > 0 && limit <= closingTime+synthesizerTime {
		return review.Artifact{}, fmt.Errorf("convener: a time limit of %s leaves nothing past the %s held back for closing and the Synthesizer", limit, closingTime+synthesizerTime)
	}
	var until deadlines
	if limit := c.budget.TimeLimit; limit > 0 {
		end := started.Add(limit)
		until = deadlines{examining: end.Add(-synthesizerTime - closingTime), synthesis: end.Add(-closingTime)}
	}

	applied, err := c.rules(ctx, request.BaseRevision)
	if err != nil {
		return review.Artifact{}, err
	}

	hunks, err := c.reader.Hunks(ctx, standing.MergeBase, standing.Head)
	if err != nil {
		return review.Artifact{}, fmt.Errorf("convener: %w", err)
	}
	// A head that adds nothing to its target has no change to review, and a
	// review of nothing would read as a clean one.
	if len(hunks) == 0 {
		c.logger.WithContext(ctx).Warn("review not run: the change is empty")
		return review.Artifact{}, fmt.Errorf("%w: %s adds nothing to %s", ErrNothingToReview, short(standing.Head), standing.Target)
	}
	diff, err := c.reader.Diff(ctx, standing.MergeBase, standing.Head, nil, repository.DiffContext{Lines: tools.ContextLines})
	if err != nil {
		return review.Artifact{}, fmt.Errorf("convener: %w", err)
	}
	found, err := exclusion.Generated(ctx, c.reader, standing, hunks)
	if err != nil {
		return review.Artifact{}, fmt.Errorf("convener: %w", err)
	}
	trees := tools.Trees{Standing: standing, Base: request.BaseRevision}
	gathered, err := gather(ctx, c.reader, trees, examinable(hunks, found.Excluded))
	if err != nil {
		return review.Artifact{}, fmt.Errorf("convener: %w", err)
	}
	if len(gathered.notApplied) > 0 {
		c.logger.WithContext(ctx).Warn("repository guidance not applied: past what a review follows", logging.Problems(len(gathered.notApplied)))
	}

	surveyed, err := opening.PrepareSurvey(opening.Survey{
		OperatorGuidance: c.operator.Guidance, Guidance: gathered.guidance, Notes: gathered.notes, Listing: gathered.listing, Readme: gathered.readme, Change: change,
		Diff: diff, Hunks: hunks, Excluded: found.Excluded, MarkedByChange: found.MarkedByChange, Rules: applied,
	})
	if errors.Is(err, opening.ErrTooLarge) {
		// HLD-Deviation (the Scout plans every review, from a map above a
		// size threshold): nothing plans from a map, so a change too large to
		// read whole is not reviewed.
		c.logger.WithContext(ctx).Warn("review not run: the change is too large to read whole")
		return review.Artifact{}, fmt.Errorf("convener: %w", err)
	}
	if err != nil {
		return review.Artifact{}, fmt.Errorf("convener: %w", err)
	}

	// A plan must place a block, so with every hunk excluded by rule there is
	// no plan for the Scout to make.
	planned := declare.Planned{Plan: review.Plan{Scope: review.ScopeWhole, Excluded: found.Excluded}, Finished: true}
	var used []spent
	if len(surveyed.Hunks()) > 0 {
		var scout spent
		if planned, scout, err = c.plan(ctx, trees, surveyed, found, applied, until.examining); err != nil {
			return review.Artifact{}, err
		}
		used = append(used, scout)
	}
	charges := 0
	for _, s := range used {
		charges += charged(s.result)
	}
	left := c.budget.TokenCap - synthesizerTokens - charges
	examined, err := c.examine(ctx, trees, change, gathered, planned.Plan, left, until.examining)
	if err != nil {
		return review.Artifact{}, err
	}
	for _, s := range examined.usage {
		charges += charged(s.result)
	}
	composed, err := c.compose(ctx, change, planned.Plan, examined.findings, max(0, c.budget.TokenCap-synthesizerTokens-charges), until.synthesis)
	if err != nil {
		return review.Artifact{}, err
	}

	risks := append(append(planned.Risks, leftOutRisks(planned.LeftOut)...), guidanceRisks(gathered.notApplied)...)
	coverage := review.Coverage{Shortfalls: append(examined.shortfalls, composed.shortfalls...)}
	verdict := c.gate.Decide(composed.findings, risks, coverage)
	finished := c.now()
	c.logger.WithContext(ctx).Info("review recorded", logging.Outcome(verdict.Outcome), logging.Duration(finished.Sub(started)))
	return review.Artifact{
		Version:         review.ArtifactVersion,
		Change:          change,
		BaseRevision:    request.BaseRevision,
		Plan:            planned.Plan,
		Findings:        composed.findings,
		Risks:           risks,
		RulesNotApplied: append(applied.NotApplied, gathered.notApplied...),
		Coverage:        coverage,
		Verdict:         verdict,
		Summary:         composed.summary,
		Usage:           c.priced(append(append(used, examined.usage...), composed.usage...)),
		StartedAt:       started,
		FinishedAt:      finished,
	}, nil
}

func (c *Convener) plan(ctx context.Context, trees tools.Trees, surveyed opening.Surveyed, found exclusion.Found, applied rules.Rules, until time.Time) (declare.Planned, spent, error) {
	scout := kit.NewScout(c.reader, trees, surveyed.Hunks(), found.Excluded, found.MarkedByChange, applied, c.logger)
	started := c.now()
	result, err := c.runner.Run(ctx, persona.Assignment{
		Persona:         "scout",
		Model:           c.model.Name,
		Charter:         charter.Scout(),
		Opening:         surveyed.Opening(),
		Task:            surveyed.Assignment(),
		MaxOutputTokens: scoutOutputTokens,
		Effort:          c.model.Effort,
		Budget:          persona.Budget{Tokens: min(scoutTokens, c.budget.TokenCap-synthesizerTokens), Turns: scoutTurns, Until: until},
	}, scout.Box)
	if err != nil {
		return declare.Planned{}, spent{}, fmt.Errorf("convener: %w", err)
	}
	planned := scout.Planning.Planned()
	if !planned.Finished {
		// HLD-Deviation (a review that exhausts its budget still publishes what
		// it found): a Scout that does not finish, out of tokens, turns or
		// time, fails the review with nothing published, where it should be
		// recorded and published as incomplete.
		// TODO: record an unplanned review as incomplete, every changed hunk
		// listed as not examined with the Scout's reason.
		c.logger.WithContext(ctx).Warn("review not run: the Scout did not plan it")
		return declare.Planned{}, spent{}, fmt.Errorf("%w: %s", ErrNotPlanned, result.Shortfall)
	}
	return planned, spent{persona: "scout", result: result, took: c.now().Sub(started)}, nil
}

// A change cannot rewrite the rules it is reviewed under, so the repository's
// are read at the base revision; what cannot be read fails the review rather
// than letting it run as though the repository had no rules.
func (c *Convener) rules(ctx context.Context, base review.Revision) (rules.Rules, error) {
	content, err := c.reader.File(ctx, base, rules.File)
	var repositoryRules rules.Repository
	switch {
	case errors.Is(err, repository.ErrNotFound):
	case err != nil:
		return rules.Rules{}, fmt.Errorf("convener: %s at the base revision: %w", rules.File, err)
	default:
		if repositoryRules, err = rules.Parse(content); err != nil {
			c.logger.WithContext(ctx).Warn("review not run: the repository's rules cannot be read", logging.Error(err))
			return rules.Rules{}, fmt.Errorf("convener: %s at the base revision: %w", rules.File, err)
		}
	}
	applied := rules.Merge(c.operator, repositoryRules)
	if len(applied.NotApplied) > 0 {
		c.logger.WithContext(ctx).Warn("repository rules not applied: the operator's rules do not admit them", logging.Problems(len(applied.NotApplied)))
	}
	return applied, nil
}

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
// TODO: count a renamed file's old path too, once a hunk carries it: a file
// moved out of a guided directory, or out of a never-skip path, escapes both.
func examinable(hunks []review.Hunk, excluded []review.Exclusion) []string {
	var paths []string
	for _, hunk := range hunks {
		if !slices.ContainsFunc(excluded, func(e review.Exclusion) bool { return e.Hunk.Path == hunk.Path }) && !slices.Contains(paths, hunk.Path) {
			paths = append(paths, hunk.Path)
		}
	}
	return paths
}

// Rules decide that a person approves a change whose own generated files
// were left out on the Scout's judgement, however the Scout put it.
func leftOutRisks(leftOut []declare.LeftOut) []review.RiskFlag {
	var risks []review.RiskFlag
	for _, file := range leftOut {
		// TODO: add that naming the generator in the repository's rules
		// excludes such a file by rule, once the repository's rules are read.
		risks = append(risks, review.RiskFlag{
			Source:   review.RiskFromRules,
			Category: "left_out_as_generated",
			Reason:   fmt.Sprintf("%s was left out of the review as generated from %s, on the Scout's judgement", file.Path, file.Source),
		})
	}
	return risks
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
