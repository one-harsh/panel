package convener

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules/exclusion"
	"github.com/one-harsh/panel/internal/tools/declare"
)

const (
	earlierHead review.Revision = "0a1b2c3d4e5f1111111111111111111111111111"
	closedAt    review.Revision = "0a1b2c3d4e5f0000000000000000000000000000"
)

var (
	earlierOpen = review.Finding{
		ID: "0a1b2c3-p1-correctness-1", Lens: review.LensCorrectness, Severity: review.SeverityAdvisory,
		Anchor: review.Anchor{Kind: review.AnchorChange}, Substance: review.Substance{Problem: "e", Impact: "i", Remedy: "r"},
		Quotes: []review.Quote{{Source: review.QuoteDescription, Text: "Name the amount"}},
	}
	earlierFixed = review.Finding{
		ID: "0a1b2c3-p1-tests-1", Lens: review.LensTests, Severity: review.SeverityBlocking,
		Anchor: review.Anchor{Kind: review.AnchorFile, Path: "tests/test_orders.py"}, Substance: review.Substance{Problem: "t", Impact: "i", Remedy: "r"},
		Citations: []review.CodeRef{{Path: "tests/test_orders.py", StartLine: 1, EndLine: 2}},
		Closure:   &review.Closure{Cause: review.ClosureFixed, At: closedAt},
	}
)

// A complete earlier review, which examined every file of the change.
func previousOf(standing review.Standing, findings ...review.Finding) *review.Artifact {
	return &review.Artifact{
		Version:  review.ArtifactVersion,
		Change:   review.Change{Repository: change.Repository, Standing: standing},
		Plan:     review.Plan{Scope: review.ScopeWhole, Partitions: []review.Partition{{ID: "p1", Hunks: []review.Hunk{editOrders, addY, newClient, newTest}}}},
		Findings: findings,
		Verdict:  review.Verdict{Outcome: review.OutcomeApprovableWithAdvisories, Holds: []review.Outcome{}},
	}
}

func movedOn() review.Standing {
	return review.Standing{Head: earlierHead, MergeBase: base, Target: "main"}
}

// What Panel cannot read is never taken as absent: a previous review that
// does not hold together stops the review before any persona runs.
func TestReview_APreviousReviewThatCannotBeCarriedReviewsNothing(t *testing.T) {
	with := func(change func(*review.Artifact)) *review.Artifact {
		previous := previousOf(movedOn(), earlierOpen, earlierFixed)
		previous.Findings = []review.Finding{earlierOpen, earlierFixed}
		change(previous)
		return previous
	}
	finding := func(change func(*review.Finding)) func(*review.Artifact) {
		return func(a *review.Artifact) {
			f := earlierOpen
			change(&f)
			a.Findings = []review.Finding{f}
		}
	}
	for name, tc := range map[string]struct {
		previous *review.Artifact
		want     string
	}{
		"another version": {with(func(a *review.Artifact) { a.Version = 2 }), "it is artifact version 2, and this Panel reads version 1"},
		"no head named": {with(func(a *review.Artifact) { a.Change.Standing.Head = "" }),
			"it does not name the repository, head, merge base and target it reviewed"},
		"another repository":   {with(func(a *review.Artifact) { a.Change.Repository = "acme/billing" }), "it is a review of acme/billing, not of acme/orders"},
		"a finding with no id": {with(finding(func(f *review.Finding) { f.ID = "" })), "a finding in it has no id"},
		"one id twice": {with(func(a *review.Artifact) { a.Findings = []review.Finding{earlierOpen, earlierOpen} }),
			"0a1b2c3-p1-correctness-1 names more than one finding in it"},
		"a member's id on another finding": {with(func(a *review.Artifact) {
			merged := earlierFixed
			merged.MergedFrom = []review.Origin{origin(earlierFixed), origin(earlierOpen)}
			a.Findings = []review.Finding{earlierOpen, merged}
		}), "0a1b2c3-p1-correctness-1 names more than one finding in it"},
		"no lens":                             {with(finding(func(f *review.Finding) { f.Lens = "" })), "0a1b2c3-p1-correctness-1 has no lens"},
		"no evidence":                         {with(finding(func(f *review.Finding) { f.Quotes = nil })), "0a1b2c3-p1-correctness-1 rests on no evidence"},
		"a head that is not a full commit id": {with(func(a *review.Artifact) { a.Change.Standing.Head = "main" }), `its head is "main", which is not a full commit id`},
		"another severity":                    {with(finding(func(f *review.Finding) { f.Severity = "minor" })), `has a severity Panel does not know, "minor"`},
		"lines with no path": {with(finding(func(f *review.Finding) { f.Anchor = review.Anchor{Kind: review.AnchorLines, StartLine: 1, EndLine: 2} })),
			"is anchored to lines without a path, or with a start after its end"},
		"a file with no path": {with(finding(func(f *review.Finding) { f.Anchor = review.Anchor{Kind: review.AnchorFile} })), "is anchored to no path"},
		"another anchor":      {with(finding(func(f *review.Finding) { f.Anchor.Kind = "commit" })), `has an anchor Panel does not know, "commit"`},
		"another closure": {with(finding(func(f *review.Finding) { f.Closure = &review.Closure{Cause: "ignored"} })),
			`is closed with a cause Panel does not know, "ignored"`},
		"a closure at no full commit id": {with(finding(func(f *review.Finding) { f.Closure = &review.Closure{Cause: review.ClosureFixed, At: "0a1b2c3d4e5f"} })),
			`is closed or found again at "0a1b2c3d4e5f", which is not a full commit id`},
		"raised at no full commit id": {with(finding(func(f *review.Finding) { f.RaisedAt = "--output=x" })), `was raised, placed or re-checked at "--output=x", which is not a full commit id`},
		"placed at no full commit id": {with(finding(func(f *review.Finding) { f.PlacedAt = "main" })), `was raised, placed or re-checked at "main", which is not a full commit id`},
		"a member raised at no full commit id": {with(finding(func(f *review.Finding) {
			f.MergedFrom = []review.Origin{{ID: f.ID, RaisedAt: "0a1b2c3d4e5f"}}
		})), "which is not a full commit id"},
		"re-checked at no full commit id": {with(finding(func(f *review.Finding) {
			f.Rechecks = []review.Recheck{{Lens: review.LensTests, Result: review.RecheckHolds}}
		})), `was raised, placed or re-checked at "", which is not a full commit id`},
		"another re-check answer": {with(finding(func(f *review.Finding) {
			f.Rechecks = []review.Recheck{{Lens: review.LensTests, Result: "wrong", At: closedAt}}
		})), `has a re-check Panel does not know, "wrong" by "tests"`},
		"a fingerprint since no review it lists": {with(func(a *review.Artifact) {
			a.Fingerprints = &review.Fingerprints{Reviewed: []review.Revision{earlierHead}, Files: map[string]review.Fingerprint{"app/orders.py": {Value: "o", Since: 1}}}
		}), "its fingerprint of app/orders.py is since review 1, and it lists 1"},
		"a Scout's risk citing nothing": {with(func(a *review.Artifact) { a.Risks = []review.RiskFlag{scoutRisk("It drops w.")} }),
			`the risk "It drops w." in it does not cite the lines it concerns`},
		"a Scout's risk citing no line": {with(func(a *review.Artifact) {
			a.Risks = []review.RiskFlag{scoutRisk("It drops w.", review.CodeRef{Path: "app/orders.py"})}
		}), "does not cite the lines it concerns"},
		"a rule's risk with an id": {with(func(a *review.Artifact) {
			a.Risks = []review.RiskFlag{{Source: review.RiskFromRules, Reason: "It edits the settings.", ID: "0a1b2c3d4e5f-risk-1"}}
		}), `the risk "It edits the settings." in it has an id, which only a Scout's risk carries`},
	} {
		t.Run(name, func(t *testing.T) {
			c := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), 1_000_000)

			_, err := c.Review(t.Context(), Request{Change: change, BaseRevision: base, Previous: tc.previous})

			assert.ErrorIs(t, err, ErrPrevious)
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

// Every case carries the findings; the plan's scope is the change since the
// earlier head only when that review was complete and the change stands there
// still or moved on from it, and which case held is logged.
func TestCarry_DecidesThePlansScope(t *testing.T) {
	unfinished := func(change func(*review.Artifact)) *review.Artifact {
		previous := previousOf(movedOn(), earlierOpen, earlierFixed)
		change(previous)
		return previous
	}
	for name, tc := range map[string]struct {
		previous *review.Artifact
		inRepo   bool
		ancestor bool
		since    review.Revision
		unmoved  bool
		reason   string
	}{
		"an incomplete earlier review": {previous: unfinished(func(a *review.Artifact) {
			a.Verdict = review.Verdict{Outcome: review.OutcomeIncomplete, Holds: []review.Outcome{review.OutcomeIncomplete}}
		}), reason: "the earlier review was not complete"},
		"an earlier review short of coverage behind a blocker": {previous: unfinished(func(a *review.Artifact) {
			a.Verdict = review.Verdict{Outcome: review.OutcomeBlocked, Holds: []review.Outcome{review.OutcomeBlocked, review.OutcomeIncomplete}}
		}), reason: "the earlier review was not complete"},
		"an earlier review with a shortfall": {previous: unfinished(func(a *review.Artifact) {
			a.Coverage.Shortfalls = []review.Shortfall{{Partition: "p1", Reason: "its budget ran out"}}
		}), reason: "the earlier review was not complete"},
		"an earlier review with no verdict": {previous: unfinished(func(a *review.Artifact) { a.Verdict = review.Verdict{} }),
			reason: "the earlier review was not complete"},
		"the change has not moved": {previous: previousOf(movedOn(), earlierOpen, earlierFixed), unmoved: true, since: earlierHead, reason: "the change has not moved since the last complete review"},
		"another target": {previous: previousOf(review.Standing{Head: earlierHead, MergeBase: base, Target: "release"}, earlierOpen, earlierFixed),
			reason: "the earlier review was of another target"},
		"a moved merge base": {previous: previousOf(review.Standing{Head: earlierHead, MergeBase: "older", Target: "main"}, earlierOpen, earlierFixed),
			reason: "the merge base moved since the earlier review"},
		"a head this checkout lacks": {previous: previousOf(movedOn(), earlierOpen, earlierFixed), reason: "the earlier review's head is not in this checkout"},
		"a head not in the history": {previous: previousOf(movedOn(), earlierOpen, earlierFixed), inRepo: true,
			reason: "the change's history was rewritten since the earlier review"},
		"a head the change moved on from": {previous: previousOf(movedOn(), earlierOpen, earlierFixed), inRepo: true, ancestor: true,
			since: earlierHead, reason: "the last complete review, at 0a1b2c3d4e5f, examined what is unchanged since"},
	} {
		t.Run(name, func(t *testing.T) {
			reader := repository.NewMockReader(t)
			now := change
			if tc.unmoved {
				now.Standing = movedOn()
			}
			if complete(*tc.previous) && !tc.unmoved && tc.previous.Change.Standing == movedOn() {
				if tc.inRepo {
					reader.EXPECT().Resolve(mock.Anything, string(earlierHead)).Return(earlierHead, nil).Once()
					reader.EXPECT().IsAncestor(mock.Anything, earlierHead, head).Return(tc.ancestor, nil).Once()
				} else {
					reader.EXPECT().Resolve(mock.Anything, string(earlierHead)).Return("", repository.ErrUnknownRef).Once()
				}
			}
			c := newConvener(t, NewMockRunner(t), reader, 1_000_000)

			carried, scoped, err := c.carry(t.Context(), Request{Change: now, Previous: tc.previous})

			require.NoError(t, err)
			assert.Equal(t, []review.Finding{earlierOpen, earlierFixed}, carried, "every earlier finding, each closure intact")
			assert.Equal(t, tc.since, scoped.since)
			assert.Equal(t, tc.reason, scoped.reason)
		})
	}
}

func TestCarry_NoPreviousReviewCarriesNothingAndExaminesTheWholeChange(t *testing.T) {
	c := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), 1_000_000)

	carried, scoped, err := c.carry(t.Context(), Request{Change: change})

	require.NoError(t, err)
	assert.Nil(t, carried)
	assert.Equal(t, scoping{}, scoped)
}

// What Panel cannot read is never taken as absent: a history git cannot read
// fails the review rather than reading as rewritten.
func TestCarry_AHistoryThatCannotBeReadReviewsNothing(t *testing.T) {
	gone := errors.New("git is gone")
	for name, expect := range map[string]func(*repository.MockReader){
		"resolving the head": func(r *repository.MockReader) {
			r.EXPECT().Resolve(mock.Anything, string(earlierHead)).Return("", gone).Once()
		},
		"asking its ancestry": func(r *repository.MockReader) {
			r.EXPECT().Resolve(mock.Anything, string(earlierHead)).Return(earlierHead, nil).Once()
			r.EXPECT().IsAncestor(mock.Anything, earlierHead, head).Return(false, gone).Once()
		},
	} {
		t.Run(name, func(t *testing.T) {
			reader := repository.NewMockReader(t)
			expect(reader)
			c := newConvener(t, NewMockRunner(t), reader, 1_000_000)

			_, _, err := c.carry(t.Context(), Request{Change: change, Previous: previousOf(movedOn(), earlierOpen)})

			assert.ErrorIs(t, err, gone)
			assert.NotErrorIs(t, err, ErrPrevious)
		})
	}
}

func TestCarry_OnlyAPersonOtherThanTheAuthorClosesAFindingByResolvingItsThread(t *testing.T) {
	resolved := func(by Resolver) Thread { return Thread{Finding: earlierOpen.ID, ResolvedBy: by, Name: "someone"} }
	for name, tc := range map[string]struct {
		threads []Thread
		closes  bool
	}{
		"a person":                         {[]Thread{resolved(ResolverPerson)}, true},
		"the author":                       {[]Thread{resolved(ResolverAuthor)}, false},
		"a program":                        {[]Thread{resolved(ResolverProgram)}, false},
		"nobody":                           {[]Thread{resolved("")}, false},
		"a person, on a later thread":      {[]Thread{resolved(""), resolved(ResolverPerson)}, false},
		"a person, on another's thread":    {[]Thread{{Finding: "another", ResolvedBy: ResolverPerson}}, false},
		"there is no thread for a finding": {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			reader := repository.NewMockReader(t)
			reader.EXPECT().Resolve(mock.Anything, string(earlierHead)).Return(earlierHead, nil).Once()
			reader.EXPECT().IsAncestor(mock.Anything, earlierHead, head).Return(true, nil).Once()
			c := newConvener(t, NewMockRunner(t), reader, 1_000_000)
			previous := previousOf(movedOn(), earlierOpen, earlierFixed)
			previous.Findings[0].Reopen, previous.Findings[0].MovedFrom = true, &review.Anchor{Kind: review.AnchorFile, Path: "app/old.py"}
			previous.Findings[0].Answer = &review.Answer{To: "r1", Reason: "It drifts."}

			carried, _, err := c.carry(t.Context(), Request{Change: change, Previous: previous, Threads: append(tc.threads, Thread{Finding: earlierFixed.ID, ResolvedBy: ResolverPerson})})

			require.NoError(t, err)
			want := earlierOpen
			if tc.closes {
				want.Closure = &review.Closure{Cause: review.ClosureResolvedByPerson, By: "someone", At: head}
			}
			assert.Equal(t, []review.Finding{want, earlierFixed}, carried, "one already closed keeps its closure, and none is reopened or moved yet")
			assert.Nil(t, previous.Findings[0].Closure, "the earlier review's own artifact is left as it was")
		})
	}
}

func TestResolvedByAuthor_OnlyTheFirstThreadOfAnOpenFindingThatItsAuthorResolved(t *testing.T) {
	later, byProgram := earlierOpen, earlierOpen
	later.ID, byProgram.ID = "later", "program"
	threads := []Thread{
		{Finding: earlierOpen.ID, ResolvedBy: ResolverAuthor}, {Finding: earlierFixed.ID, ResolvedBy: ResolverAuthor},
		{Finding: later.ID}, {Finding: later.ID, ResolvedBy: ResolverAuthor}, {Finding: byProgram.ID, ResolvedBy: ResolverProgram},
	}

	resolved := resolvedByAuthor([]review.Finding{earlierOpen, earlierFixed, later, byProgram}, threads)

	assert.Equal(t, map[review.FindingID]bool{earlierOpen.ID: true}, resolved)
}

func TestReopen_AFindingWhoseAuthorResolvedItsThreadIsReopenedOnlyWhileItHolds(t *testing.T) {
	holding := func(id string, at review.Revision) review.Finding {
		finding := raised(id, review.LensCorrectness)
		finding.Rechecks = []review.Recheck{{Lens: review.LensCorrectness, Result: review.RecheckHolds, At: at}}
		return finding
	}
	closed := holding("closed", head)
	closed.Closure = &review.Closure{Cause: review.ClosureAccepted}
	for name, tc := range map[string]struct {
		since    review.Revision
		reopened []review.FindingID
	}{
		"the change moved, and only one was re-checked at its head": {earlierHead, []review.FindingID{"held"}},
		"the change has not moved, so none needed a re-check":       {head, []review.FindingID{"held", "earlier"}},
	} {
		t.Run(name, func(t *testing.T) {
			c := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), 500_000)
			r := afterPlanCarrying(review.Plan{})
			r.scoping = scoping{since: tc.since}
			r.findings = []review.Finding{holding("held", head), holding("earlier", earlierHead), holding("unresolved", head), closed}
			r.resolvedByAuthor = map[review.FindingID]bool{"held": true, "earlier": true, "closed": true}

			c.reopen(t.Context(), r)

			var reopened []review.FindingID
			for _, finding := range r.findings {
				if finding.Reopen {
					reopened = append(reopened, finding.ID)
				}
			}
			assert.Equal(t, tc.reopened, reopened)
		})
	}
}

func TestCountedReplies_OnlyThoseOfTheAuthorAndOfWritersCount(t *testing.T) {
	c := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), 1_000_000)

	counted, onRisks := c.countedReplies(t.Context(), []Thread{
		{Finding: "e1", Replies: []Reply{{By: "ann", Role: ReplyRoleAuthor, Body: "a"}, {By: "passer-by", Role: "other", Body: "b"}, {By: "jo", Role: ReplyRoleWriter, Body: "c"}}},
		{Finding: "e1", Replies: []Reply{{By: "ann", Role: ReplyRoleAuthor, Body: "on a later thread"}}},
		{Risk: "r1", Replies: []Reply{{By: "jo", Role: ReplyRoleWriter, Body: "d"}}},
		{Risk: "r1", Replies: []Reply{{By: "jo", Role: ReplyRoleWriter, Body: "on a later thread"}}},
	})

	assert.Equal(t, map[review.FindingID][]review.Reply{"e1": {{By: "ann", ByAuthor: true, Body: "a"}, {By: "jo", Body: "c"}}}, counted)
	assert.Equal(t, map[review.RiskID][]review.Reply{"r1": {{By: "jo", Body: "d"}}}, onRisks)
}

func TestCountedComments_ABareCommandAndAStrangersAreLeftOut(t *testing.T) {
	c := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), 1_000_000)
	by := func(role ReplyRole, body string) Reply { return Reply{By: "jo", Role: role, Body: body} }

	kept, left := c.countedComments(t.Context(), []Reply{
		by(ReplyRoleWriter, " /panel\n"), by("other", "/panel"), by("other", "+1"), by(ReplyRoleAuthor, "/panel The caller rounds."), by(ReplyRoleWriter, "Agreed."),
	})

	assert.Equal(t, []review.Reply{{By: "jo", ByAuthor: true, Body: "/panel The caller rounds."}, {By: "jo", Body: "Agreed."}}, kept)
	assert.Equal(t, 1, left)
}

func TestTakenIDs_EveryCarriedIDAndEveryMembersOwn(t *testing.T) {
	merged := earlierOpen
	merged.MergedFrom = []review.Origin{origin(earlierOpen), {ID: "0a1b2c3-p1-security-1"}}

	assert.Equal(t, []review.FindingID{"0a1b2c3-p1-correctness-1", "0a1b2c3-p1-security-1", "0a1b2c3-p1-tests-1"},
		takenIDs([]review.Finding{merged, earlierFixed}))
}

// A Specialist is shown what it must not raise again: open findings and those
// a person closed, in its partition's files or about the change as a whole,
// and never one closed as fixed.
func TestEarlierIn_OpenOrPersonClosedFindingsInThePartitionOrOnTheWholeChange(t *testing.T) {
	partition := review.Partition{ID: "p1", Hunks: []review.Hunk{editOrders, {Path: "app/prices.py", OldPath: "app/price.py"}}}
	at := func(id string, anchor review.Anchor, closure *review.Closure) review.Finding {
		f := earlierOpen
		f.ID, f.Anchor, f.Closure = review.FindingID(id), anchor, closure
		return f
	}
	lines := review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 40, EndLine: 41}
	closed := func(cause review.ClosureCause) *review.Closure { return &review.Closure{Cause: cause, At: closedAt} }
	restingOn := func(id string, cause review.ClosureCause, result review.RecheckResult, path string) review.Finding {
		f := at(id, review.Anchor{Kind: review.AnchorFile, Path: "proto/x.proto"}, closed(cause))
		f.Rechecks = []review.Recheck{{Lens: review.LensCorrectness, Result: result, Citations: []review.CodeRef{{Path: path, StartLine: 1, EndLine: 2}}, At: closedAt}}
		return f
	}
	mergedWith := func(id string, member review.Anchor, closure *review.Closure) review.Finding {
		f := at(id, review.Anchor{Kind: review.AnchorFile, Path: "proto/x.proto"}, closure)
		f.MergedFrom = []review.Origin{origin(f), {ID: "0a1b2c3-p2-tests-1", Lens: review.LensTests, Anchor: member}}
		return f
	}
	carried := []review.Finding{
		at("open-lines", lines, nil),
		at("open-renamed-file", review.Anchor{Kind: review.AnchorFile, Path: "app/price.py"}, nil),
		at("open-change", review.Anchor{Kind: review.AnchorChange}, nil),
		at("open-elsewhere", review.Anchor{Kind: review.AnchorFile, Path: "proto/x.proto"}, nil),
		at("fixed", lines, closed(review.ClosureFixed)),
		at("withdrawn", lines, closed(review.ClosureWithdrawn)),
		at("accepted", lines, closed(review.ClosureAccepted)),
		at("resolved", review.Anchor{Kind: review.AnchorChange}, closed(review.ClosureResolvedByPerson)),
		restingOn("withdrawn-by-code-here", review.ClosureWithdrawn, review.RecheckWithdrawn, "app/orders.py"),
		restingOn("withdrawn-by-a-renamed-file", review.ClosureWithdrawn, review.RecheckWithdrawn, "app/price.py"),
		restingOn("withdrawn-by-code-elsewhere", review.ClosureWithdrawn, review.RecheckWithdrawn, "app/report.py"),
		restingOn("held-by-code-here", review.ClosureWithdrawn, review.RecheckHolds, "app/orders.py"),
		restingOn("accepted-by-code-here", review.ClosureAccepted, review.RecheckAccepted, "app/orders.py"),
		mergedWith("merged-with-one-here", lines, nil),
		mergedWith("merged-with-one-on-the-change", review.Anchor{Kind: review.AnchorChange}, closed(review.ClosureAccepted)),
		mergedWith("merged-with-one-elsewhere", review.Anchor{Kind: review.AnchorFile, Path: "app/report.py"}, nil),
		mergedWith("merged-and-fixed", lines, closed(review.ClosureFixed)),
	}

	var shown []review.FindingID
	for _, finding := range earlierIn(partition, carried) {
		shown = append(shown, finding.ID)
	}

	assert.Equal(t, []review.FindingID{"open-lines", "open-renamed-file", "open-change", "withdrawn", "accepted", "resolved", "withdrawn-by-code-here", "withdrawn-by-a-renamed-file",
		"merged-with-one-here", "merged-with-one-on-the-change"}, shown)
}

// Carried findings stand as findings of this review: the open one with the
// repeat the Synthesizer merged into it, keeping its id and place, and the
// closed one as it was.
func TestCompose_ARepeatOfAnEarlierOpenFindingJoinsIt(t *testing.T) {
	runner := NewMockRunner(t)
	var given persona.Assignment
	runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(ctx context.Context, a persona.Assignment, box persona.Toolbox) (persona.Result, error) {
			given = a
			_, err := box.Run(ctx, "submit_review", []byte(`{"merges":[{"findings":["`+string(earlierOpen.ID)+`","`+string(blocking.ID)+`"],`+
				`"lead":"`+string(earlierOpen.ID)+`"}],"summary":"One issue, raised again."}`))
			return persona.Result{Finished: true}, err
		}).Once()
	c := newConvener(t, runner, repository.NewMockReader(t), 500_000+synthesizerTokens)

	r := afterExamining([]review.Finding{blocking, advisory}, fixed)
	r.carried = []review.Finding{earlierOpen, earlierFixed}
	err := c.compose(t.Context(), r)

	require.NoError(t, err)
	text := given.Opening[0].Text
	assert.Contains(t, text, `<material kind="earlier_finding">`+"\n"+string(earlierOpen.ID))
	assert.Contains(t, text, `<material kind="closed_finding">`+"\n"+string(earlierFixed.ID))
	assert.Equal(t, synthesizerTokens+4*synthesizerTokensPerFinding, given.Budget.Tokens, "earlier findings count toward the budget, closed ones too")
	joined := earlierOpen
	joined.Severity = review.SeverityBlocking
	joined.MergedFrom = []review.Origin{origin(earlierOpen), origin(blocking)}
	assert.Equal(t, []review.Finding{joined, earlierFixed, advisory}, r.findings)
	assert.Equal(t, "One issue, raised again.", r.summary)
	assert.Empty(t, r.shortfalls)
}

// An earlier finding still open stands in this review, so the Synthesizer is
// run for the summary even when nothing new was found.
func TestCompose_WithOnlyEarlierFindingsTheyAreCarriedAndStillSummarized(t *testing.T) {
	runner := NewMockRunner(t)
	runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).Return(persona.Result{Shortfall: "its model refused to continue"}, nil).Once()
	c := newConvener(t, runner, repository.NewMockReader(t), 500_000+synthesizerTokens)

	r := afterExamining(nil, fixed)
	r.carried = []review.Finding{earlierOpen, earlierFixed}
	err := c.compose(t.Context(), r)

	require.NoError(t, err)
	assert.Equal(t, []review.Finding{earlierOpen, earlierFixed}, r.findings)
	require.Len(t, r.used, 1)
	assert.Equal(t, "synthesizer", r.used[0].persona)
}

func TestCompose_ASynthesizerThatDoesNotFinishLeavesEarlierFindingsInTheirPlace(t *testing.T) {
	runner := NewMockRunner(t)
	runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).Return(persona.Result{Shortfall: "its model refused to continue"}, nil).Once()
	c := newConvener(t, runner, repository.NewMockReader(t), 500_000+synthesizerTokens)

	r := afterExamining([]review.Finding{blocking}, fixed)
	r.carried = []review.Finding{earlierFixed, earlierOpen}
	err := c.compose(t.Context(), r)

	require.NoError(t, err)
	assert.Equal(t, []review.Finding{earlierFixed, earlierOpen, blocking}, r.findings)
}

func TestIntact_AcceptsARepeatJoiningAnEarlierFinding(t *testing.T) {
	joined := earlierOpen
	joined.Severity = review.SeverityBlocking
	joined.MergedFrom = []review.Origin{origin(earlierOpen), origin(blocking)}
	assert.NoError(t, intact([]review.Finding{earlierOpen}, []review.Finding{blocking}, nil, []review.Finding{joined}))
	assert.NoError(t, intact([]review.Finding{earlierOpen}, []review.Finding{blocking}, nil, []review.Finding{earlierOpen, blocking}))

	// An earlier finding merged before keeps the members it already holds.
	before := review.Origin{ID: "0a1b2c3-p1-security-1", Lens: review.LensSecurity, Severity: review.SeverityAdvisory,
		Anchor: review.Anchor{Kind: review.AnchorChange}, Substance: review.Substance{Problem: "s", Impact: "i", Remedy: "r"}}
	mergedBefore := earlierOpen
	mergedBefore.MergedFrom = []review.Origin{origin(earlierOpen), before}
	again := mergedBefore
	again.MergedFrom = []review.Origin{origin(earlierOpen), before, origin(advisory)}
	assert.NoError(t, intact([]review.Finding{mergedBefore}, []review.Finding{advisory}, nil, []review.Finding{again}))
	assert.NoError(t, intact([]review.Finding{mergedBefore}, []review.Finding{advisory}, nil, []review.Finding{mergedBefore, advisory}))
}

func linked(finding review.Finding, closed review.FindingID) review.Finding {
	finding.RecursOf = closed
	return finding
}

func TestIntact_AcceptsANewFindingLinkedToAClosedOne(t *testing.T) {
	merged := linked(blocking, earlierFixed.ID)
	merged.MergedFrom = []review.Origin{origin(advisory), origin(blocking)}
	closed := []review.Finding{earlierFixed}

	assert.NoError(t, intact(nil, []review.Finding{advisory, blocking}, closed, []review.Finding{advisory, linked(blocking, earlierFixed.ID)}))
	assert.NoError(t, intact(nil, []review.Finding{advisory, blocking}, closed, []review.Finding{merged}))
}

func TestIntact_RefusesAnEarlierFindingLostOrOutranked(t *testing.T) {
	secondEarlier := earlierFixed
	secondEarlier.Closure = nil
	before := review.Origin{ID: "0a1b2c3-p1-security-1", Lens: review.LensSecurity, Severity: review.SeverityAdvisory,
		Anchor: review.Anchor{Kind: review.AnchorChange}, Substance: review.Substance{Problem: "s", Impact: "i", Remedy: "r"}}
	mergedBefore := earlierOpen
	mergedBefore.MergedFrom = []review.Origin{origin(earlierOpen), before}
	joined := func(lead review.Finding, change func(*review.Finding), members ...review.Finding) review.Finding {
		f := lead
		f.Severity = review.SeverityBlocking
		f.MergedFrom = nil
		for _, member := range members {
			f.MergedFrom = append(f.MergedFrom, originsOf(member)...)
		}
		change(&f)
		return f
	}
	keep := func(*review.Finding) {}

	for name, tc := range map[string]struct {
		earlier, reviewed []review.Finding
		want              string
	}{
		"an earlier finding dropped": {[]review.Finding{earlierOpen}, []review.Finding{blocking}, "0a1b2c3-p1-correctness-1 was dropped"},
		"a merge led by the new finding": {[]review.Finding{earlierOpen}, []review.Finding{joined(blocking, keep, earlierOpen, blocking)},
			"p1-security-1 is led by a new finding, not by the earlier 0a1b2c3-p1-correctness-1 it holds"},
		"two earlier findings merged": {[]review.Finding{earlierOpen, secondEarlier}, []review.Finding{joined(earlierOpen, keep, earlierOpen, secondEarlier, blocking)},
			"0a1b2c3-p1-correctness-1 merges the earlier findings"},
		"a member merged before left out": {[]review.Finding{mergedBefore}, []review.Finding{joined(mergedBefore, func(f *review.Finding) {
			f.MergedFrom = []review.Origin{origin(earlierOpen), origin(blocking)}
		})}, "does not carry every member of 0a1b2c3-p1-correctness-1"},
		"a member merged before reworded": {[]review.Finding{mergedBefore}, []review.Finding{joined(mergedBefore, func(f *review.Finding) {
			f.MergedFrom[1].Substance.Problem = "softer"
		}, mergedBefore, blocking)}, "does not carry 0a1b2c3-p1-security-1 as it was recorded"},
		"a member shown twice": {[]review.Finding{earlierOpen}, []review.Finding{joined(earlierOpen, func(f *review.Finding) {
			f.MergedFrom = append(f.MergedFrom, origin(blocking))
		}, earlierOpen, blocking)}, "p1-security-1 appears more than once"},
		"the lead's identity changed": {[]review.Finding{earlierOpen}, []review.Finding{joined(earlierOpen, func(f *review.Finding) {
			f.Substance.Problem = "reworded"
		}, earlierOpen, blocking)}, "0a1b2c3-p1-correctness-1 does not keep its lead's identity"},
		"where the lead was raised changed": {[]review.Finding{earlierOpen}, []review.Finding{joined(earlierOpen, func(f *review.Finding) {
			f.RaisedAt = closedAt
		}, earlierOpen, blocking)}, "0a1b2c3-p1-correctness-1 does not keep its lead's identity"},
		"what the lead remains of changed": {[]review.Finding{earlierOpen}, []review.Finding{joined(earlierOpen, func(f *review.Finding) {
			f.RemainsOf = "e1"
		}, earlierOpen, blocking)}, "0a1b2c3-p1-correctness-1 does not keep its lead's identity"},
		"a member's head changed": {[]review.Finding{earlierOpen}, []review.Finding{joined(earlierOpen, func(f *review.Finding) {
			f.MergedFrom[1].RaisedAt = closedAt
		}, earlierOpen, blocking)}, "does not carry p1-security-1 as it was recorded"},
		"an earlier finding linked to a closed one": {[]review.Finding{earlierOpen}, []review.Finding{linked(earlierOpen, earlierFixed.ID), blocking},
			`0a1b2c3-p1-correctness-1 cannot raise "0a1b2c3-p1-tests-1" again`},
		"a new finding linked to one still open": {[]review.Finding{earlierOpen}, []review.Finding{earlierOpen, linked(blocking, earlierOpen.ID)},
			`p1-security-1 cannot raise "0a1b2c3-p1-correctness-1" again`},
	} {
		t.Run(name, func(t *testing.T) {
			assert.ErrorContains(t, intact(tc.earlier, []review.Finding{blocking}, []review.Finding{earlierFixed}, tc.reviewed), tc.want)
		})
	}
}

func narrowing(hunks []review.Hunk, excluded []review.Exclusion, earlier review.Plan) *reviewing {
	return &reviewing{
		request: Request{Change: change},
		hunks:   hunks,
		found:   exclusion.Found{Excluded: excluded},
		scoping: scoping{since: earlierHead, reason: "the last complete review, at 0a1b2c3d4e5f, examined what is unchanged since", earlier: earlier},
	}
}

// Nothing is silently lost: a hunk is left out of the plan's scope only when
// nothing since the earlier head reaches its lines and the earlier review
// examined its file; any doubt leaves it in.
func TestNarrow_LeavesOutOnlyHunksUnchangedInFilesTheEarlierReviewExamined(t *testing.T) {
	logo := review.Hunk{Path: "img/logo.png"}
	cut := review.Hunk{Path: "app/util.py", OldStart: 5, OldLines: 2, NewStart: 4}
	vendored := review.Hunk{Path: "vendor/lib.py", NewStart: 1, NewLines: 3}
	hunks := []review.Hunk{editOrders, addY, newClient, newTest, logo, cut, vendored}
	earlier := review.Plan{
		Partitions: []review.Partition{{ID: "p1", Hunks: []review.Hunk{editOrders, addY, logo}}},
		// Examined there or at a review before it, as this one records it.
		ExaminedEarlier: []review.Hunk{newTest, cut},
		Excluded:        []review.Exclusion{{Hunk: newClient, Reason: "generated"}},
	}
	moved := []review.Hunk{
		{Path: "app/orders.py", OldStart: 3, OldLines: 1, NewStart: 3, NewLines: 1},
		{Path: "proto/x.proto", OldStart: 8, OldLines: 1, NewStart: 9, NewLines: 2},
		{Path: "img/logo.png"},
		{Path: "app/util.py", OldStart: 5, OldLines: 1, NewStart: 4},
	}
	reader := repository.NewMockReader(t)
	reader.EXPECT().Hunks(mock.Anything, earlierHead, head).Return(moved, nil).Once()
	c := newConvener(t, NewMockRunner(t), reader, 1_000_000)
	r := narrowing(hunks, []review.Exclusion{{Hunk: vendored, Reason: "vendored"}}, earlier)

	require.NoError(t, c.narrow(t.Context(), r))

	assert.Equal(t, []review.Hunk{addY, newTest}, r.unchanged,
		"its lines touched, its file excluded earlier, a file changed with no line, or lines cut beside it: each is examined anew")
	assert.Equal(t, earlierHead, r.scoping.since)
}

func TestNarrow_NothingLeftToExamineAnewExaminesTheWholeChange(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().Hunks(mock.Anything, earlierHead, head).Return([]review.Hunk{{Path: "vendor/lib.py", NewStart: 1, NewLines: 1}}, nil).Once()
	c := newConvener(t, NewMockRunner(t), reader, 1_000_000)
	vendored := review.Hunk{Path: "vendor/lib.py", NewStart: 1, NewLines: 3}
	r := narrowing([]review.Hunk{editOrders, vendored}, []review.Exclusion{{Hunk: vendored, Reason: "vendored"}},
		review.Plan{Partitions: []review.Partition{{ID: "p1", Hunks: []review.Hunk{editOrders}}}})

	require.NoError(t, c.narrow(t.Context(), r))

	assert.Empty(t, r.unchanged)
	assert.Equal(t, scoping{reason: "nothing changed since the earlier review is left to examine"}, r.scoping)
}

// What Panel cannot read is never taken as absent: what changed since the
// earlier head, unread, fails the review rather than narrowing it.
func TestNarrow_WhatChangedSinceThatCannotBeReadFailsTheReview(t *testing.T) {
	gone := errors.New("git is gone")
	reader := repository.NewMockReader(t)
	reader.EXPECT().Hunks(mock.Anything, earlierHead, head).Return(nil, gone).Once()
	c := newConvener(t, NewMockRunner(t), reader, 1_000_000)

	err := c.narrow(t.Context(), narrowing([]review.Hunk{editOrders}, nil, review.Plan{}))

	assert.ErrorIs(t, err, gone)
}

// A re-review examines anew only what changed since the last complete review,
// and records every other hunk as examined there; the Scout may widen it to
// the whole change, saying why.
func TestReview_ANarrowedReviewRecordsTheHunksOutsideItsScopeAsExaminedEarlier(t *testing.T) {
	const narrowed = `{"intent":"Name the amount.","risks":[],"partitions":[{"questions":["Does total still return the product?"],` +
		`"lenses":["correctness","security","intent_and_scope","tests"]}]}`
	const widened = `{"intent":"Name the amount.","widen":"The new commit makes the amount the schema's own.","risks":[],"partitions":[` +
		`{"questions":["Does total still return the product?"],"lenses":["correctness","security","intent_and_scope","tests"]}],` +
		`"generated":[{"path":"gen/x_pb2.py","decision":"review"}]}`
	for name, tc := range map[string]struct {
		plan       string
		scope      review.Scope
		since      review.Revision
		reason     string
		partition  []review.Hunk
		examinedAt []review.Hunk
	}{
		"narrowed": {plan: narrowed, scope: review.ScopeDelta, since: earlierHead,
			reason:    "the last complete review, at 0a1b2c3d4e5f, examined what is unchanged since",
			partition: []review.Hunk{editOrders}, examinedAt: []review.Hunk{addY, newClient, newTest}},
		"widened by the Scout": {plan: widened, scope: review.ScopeWhole, reason: "The new commit makes the amount the schema's own.",
			partition: []review.Hunk{editOrders, addY, newClient, newTest}},
	} {
		t.Run(name, func(t *testing.T) {
			reader := newReader(t, files(), changePatch())
			reader.EXPECT().Resolve(mock.Anything, string(earlierHead)).Return(earlierHead, nil).Once()
			reader.EXPECT().IsAncestor(mock.Anything, earlierHead, head).Return(true, nil).Once()
			reader.EXPECT().Hunks(mock.Anything, earlierHead, head).
				Return([]review.Hunk{{Path: "app/orders.py", OldStart: 3, OldLines: 1, NewStart: 3, NewLines: 1}}, nil).Once()
			var scoutTask string
			runner := NewMockRunner(t)
			runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
				func(ctx context.Context, a persona.Assignment, box persona.Toolbox) (persona.Result, error) {
					switch a.Persona {
					case "scout":
						scoutTask = a.Task
						_, err := box.Run(ctx, "submit_plan", []byte(tc.plan))
						return persona.Result{Finished: true}, err
					case "synthesizer":
						return persona.Result{Shortfall: "its model refused to continue"}, nil
					}
					if a.Partition == "" {
						return persona.Result{Shortfall: "its model refused to continue"}, nil
					}
					_, err := box.Run(ctx, "finish", []byte(`{}`))
					return persona.Result{Finished: true}, err
				})
			c := newConvener(t, runner, reader, 1_000_000)
			c.gate.(*MockGate).EXPECT().Decide(mock.Anything, mock.Anything, mock.Anything).Return(review.Verdict{Outcome: review.OutcomeApprovableWithAdvisories}).Once()

			artifact, err := c.Review(t.Context(), Request{Change: change, BaseRevision: base, Previous: previousOf(movedOn(), earlierOpen, earlierFixed)})

			require.NoError(t, err)
			assert.Equal(t, `<assignment role="scout">
This change is examined as one partition. Submit one, without its blocks: Panel places them.

Unchanged since the last complete review, which examined them: h2, h3, h4.
Panel leaves these out of the partition: plan the rest, and raise new risks only from the rest. `+
				`Only if the rest changes what the change sets out to do, or how its parts connect, give widen, and Panel places every block; risks may then come from any block.
</assignment>`, scoutTask)
			plan := artifact.Plan
			assert.Equal(t, tc.scope, plan.Scope)
			assert.Equal(t, tc.since, plan.Since)
			assert.Equal(t, tc.reason, plan.ScopeReason)
			require.Len(t, plan.Partitions, 1)
			assert.Equal(t, tc.partition, plan.Partitions[0].Hunks)
			assert.Equal(t, tc.examinedAt, plan.ExaminedEarlier)
			assert.Empty(t, plan.Excluded)
			assert.Equal(t, []review.Finding{earlierOpen, earlierFixed}, artifact.Findings)
		})
	}
}

// Nothing is silently lost: a narrowed review the Scout never planned records
// the whole change, and says why, rather than a scope with no reason.
func TestReview_ANarrowedReviewTheScoutDidNotPlanSaysWhyItsScopeIsWhole(t *testing.T) {
	reader := newReader(t, files(), changePatch())
	reader.EXPECT().Resolve(mock.Anything, string(earlierHead)).Return(earlierHead, nil).Once()
	reader.EXPECT().IsAncestor(mock.Anything, earlierHead, head).Return(true, nil).Once()
	reader.EXPECT().Hunks(mock.Anything, earlierHead, head).
		Return([]review.Hunk{{Path: "app/orders.py", OldStart: 3, OldLines: 1, NewStart: 3, NewLines: 1}}, nil).Once()
	runner := NewMockRunner(t)
	runner.EXPECT().Run(mock.Anything, mock.MatchedBy(func(a persona.Assignment) bool { return a.Persona == "scout" }), mock.Anything).
		Return(persona.Result{Shortfall: "its budget ran out before it finished", RanOut: true}, nil).Once()
	runner.EXPECT().Run(mock.Anything, mock.MatchedBy(func(a persona.Assignment) bool { return a.Persona == "specialist" && a.Partition == "" }), mock.Anything).
		Return(persona.Result{Shortfall: "its model refused to continue"}, nil).Once()
	runner.EXPECT().Run(mock.Anything, mock.MatchedBy(func(a persona.Assignment) bool { return a.Persona == "synthesizer" }), mock.Anything).
		Return(persona.Result{Shortfall: "its model refused to continue"}, nil).Once()
	c := newConvener(t, runner, reader, 1_000_000)
	c.gate.(*MockGate).EXPECT().Decide(mock.Anything, mock.Anything, mock.Anything).Return(review.Verdict{Outcome: review.OutcomeIncomplete}).Once()

	artifact, err := c.Review(t.Context(), Request{Change: change, BaseRevision: base, Previous: previousOf(movedOn(), earlierOpen, earlierFixed)})

	require.NoError(t, err)
	assert.Equal(t, review.ScopeWhole, artifact.Plan.Scope)
	assert.Empty(t, artifact.Plan.Since)
	assert.Equal(t, "the Scout did not plan the narrowed review, so every changed hunk is listed as not examined", artifact.Plan.ScopeReason)
	require.NotEmpty(t, artifact.Coverage.Shortfalls)
	assert.Equal(t, []review.Hunk{editOrders, addY, newClient, newTest}, artifact.Coverage.Shortfalls[0].Hunks)
	assert.Equal(t, review.Shortfall{Lens: review.LensCorrectness, Reason: "earlier findings were not re-checked, so they stay open: its model refused to continue"},
		artifact.Coverage.Shortfalls[1], "earlier findings are re-checked whether or not the change was planned")
}

func TestReview_ANarrowedReviewTooLargeToPlanSaysWhyItsScopeIsWhole(t *testing.T) {
	patch := patchTooLargeToPlan()
	reader := newReaderOf(t, files(), patch, patch.Hunks)
	reader.EXPECT().Resolve(mock.Anything, string(earlierHead)).Return(earlierHead, nil).Once()
	reader.EXPECT().IsAncestor(mock.Anything, earlierHead, head).Return(true, nil).Once()
	reader.EXPECT().Hunks(mock.Anything, earlierHead, head).Return(patch.Hunks[:1], nil).Once()
	c := newConvener(t, NewMockRunner(t), reader, 1_000_000)
	c.gate.(*MockGate).EXPECT().Decide(mock.Anything, mock.Anything, mock.Anything).Return(review.Verdict{Outcome: review.OutcomeIncomplete}).Once()

	artifact, err := c.Review(t.Context(), Request{Change: change, BaseRevision: base, Previous: previousOf(movedOn())})

	require.NoError(t, err)
	assert.Equal(t, review.ScopeWhole, artifact.Plan.Scope)
	assert.Equal(t, "the change is too large to plan, so every changed hunk is listed as not examined", artifact.Plan.ScopeReason)
}

// Intact holds every carried open finding to be in what the Synthesizer
// composed; one missing all the same stands as it was carried, never as an
// empty finding.
func TestInOrder_KeepsACarriedOpenFindingTheComposedListLacks(t *testing.T) {
	assert.Equal(t, []review.Finding{earlierOpen, earlierFixed, blocking},
		inOrder([]review.Finding{earlierOpen, earlierFixed}, []review.Finding{blocking}))
}

func TestWellFormedFinding_AClosureAtASHA256CommitIDIsCarried(t *testing.T) {
	finding := earlierFixed
	finding.Closure = &review.Closure{Cause: review.ClosureFixed, At: review.Revision(strings.Repeat("0a1b2c3d", 8))}

	assert.NoError(t, wellFormedFinding(finding))
}

func scoutRisk(reason string, citations ...review.CodeRef) review.RiskFlag {
	return review.RiskFlag{Source: review.RiskFromScout, Reason: reason, Citations: citations}
}

// A risk the Scout raised stands while the lines it concerns are unchanged, and
// its citation follows them; any doubt has it judged again.
func TestNarrow_AnEarlierRiskStandsOnlyWhileNothingTouchedItsLines(t *testing.T) {
	cut := review.Hunk{Path: "app/util.py", OldStart: 30, OldLines: 5, NewStart: 29}
	lines := func(path string, start, end int) review.CodeRef {
		return review.CodeRef{Path: path, StartLine: start, EndLine: end}
	}
	removed := func(start, end int) review.CodeRef {
		return review.CodeRef{Path: "app/util.py", StartLine: start, EndLine: end, At: review.SideMergeBase}
	}
	for name, tc := range map[string]struct {
		cites, now review.CodeRef
		moved      review.Hunk
		stands     bool
	}{
		"another file moved":           {cites: lines("a.py", 10, 12), now: lines("a.py", 10, 12), moved: review.Hunk{Path: "b.py", OldStart: 10, OldLines: 1, NewStart: 10, NewLines: 1}, stands: true},
		"lines added above it":         {cites: lines("a.py", 10, 12), now: lines("a.py", 14, 16), moved: review.Hunk{Path: "a.py", OldStart: 2, NewStart: 3, NewLines: 4}, stands: true},
		"a line added atop its file":   {cites: lines("a.py", 10, 12), now: lines("a.py", 11, 13), moved: review.Hunk{Path: "a.py", NewStart: 1, NewLines: 1}, stands: true},
		"lines removed above it":       {cites: lines("a.py", 10, 12), now: lines("a.py", 8, 10), moved: review.Hunk{Path: "a.py", OldStart: 2, OldLines: 2, NewStart: 1}, stands: true},
		"lines edited below it":        {cites: lines("a.py", 10, 12), now: lines("a.py", 10, 12), moved: review.Hunk{Path: "a.py", OldStart: 13, OldLines: 1, NewStart: 13, NewLines: 9}, stands: true},
		"one of its lines edited":      {cites: lines("a.py", 10, 12), now: lines("a.py", 10, 13), moved: review.Hunk{Path: "a.py", OldStart: 11, OldLines: 1, NewStart: 11, NewLines: 2}},
		"lines added inside it":        {cites: lines("a.py", 10, 12), now: lines("a.py", 10, 13), moved: review.Hunk{Path: "a.py", OldStart: 10, NewStart: 11, NewLines: 1}},
		"all of it removed":            {cites: lines("a.py", 10, 12), now: lines("a.py", 10, 12), moved: review.Hunk{Path: "a.py", OldStart: 9, OldLines: 5, NewStart: 8}},
		"its file renamed":             {cites: lines("a.py", 10, 12), now: lines("c.py", 10, 12), moved: review.Hunk{Path: "c.py", OldPath: "a.py", OldStart: 90, OldLines: 1, NewStart: 90, NewLines: 1}},
		"a binary changed again":       {cites: lines("logo.png", 1, 1), now: lines("logo.png", 1, 1), moved: review.Hunk{Path: "logo.png"}},
		"what it removed, left alone":  {cites: removed(31, 32), now: removed(31, 32), moved: review.Hunk{Path: "app/util.py", OldStart: 2, NewStart: 3, NewLines: 4}, stands: true},
		"what it removed, put back":    {cites: removed(31, 32), now: removed(31, 32), moved: review.Hunk{Path: "app/util.py", OldStart: 29, NewStart: 30, NewLines: 5}},
		"what no earlier hunk removed": {cites: removed(90, 90), now: removed(90, 90), moved: review.Hunk{Path: "b.py", OldStart: 1, OldLines: 1, NewStart: 1, NewLines: 1}},
	} {
		t.Run(name, func(t *testing.T) {
			reader := repository.NewMockReader(t)
			reader.EXPECT().Hunks(mock.Anything, earlierHead, head).Return([]review.Hunk{tc.moved}, nil).Once()
			c := newConvener(t, NewMockRunner(t), reader, 1_000_000)
			r := narrowing([]review.Hunk{editOrders}, nil, review.Plan{Partitions: []review.Partition{{ID: "p1", Hunks: []review.Hunk{cut}}}})
			r.earlierRisks = []review.RiskFlag{{Source: review.RiskFromRules, Category: "named_by_rules", Reason: "worked out afresh"}, scoutRisk("It drops w.", tc.cites)}

			require.NoError(t, c.narrow(t.Context(), r))

			want := []review.RiskFlag{scoutRisk("It drops w.", tc.now)}
			if tc.stands {
				assert.Equal(t, want, r.carriedRisks)
				assert.Empty(t, r.risksToJudge)
			} else {
				assert.Empty(t, r.carriedRisks)
				assert.Equal(t, want, r.risksToJudge)
			}
		})
	}
}

func TestCarriedRisks_ReopenNothingAndKnowAtLeastTheLastHeadTheirLinesStoodAt(t *testing.T) {
	recorded, unrecorded := scoutRisk("It drops w."), scoutRisk("It drops x.")
	recorded.RaisedAt, recorded.Reopen, unrecorded.Reopen = head, review.RiskReopenUnchanged, review.RiskReopenRaisedAgain
	fromRules := review.RiskFlag{Source: review.RiskFromRules, Reason: "worked out afresh"}
	previous := review.Artifact{Change: review.Change{Standing: review.Standing{Head: earlierHead}}, Risks: []review.RiskFlag{recorded, unrecorded, fromRules}}

	risks := carriedRisks(previous)

	recorded.Reopen, unrecorded.Reopen, unrecorded.RaisedAt = "", "", earlierHead
	assert.Equal(t, []review.RiskFlag{recorded, unrecorded, fromRules}, risks)
	assert.Equal(t, review.RiskReopenUnchanged, previous.Risks[0].Reopen, "the previous review is left as it was")
}

func TestRisksResolvedByAuthor_OnlyTheFirstThreadOfARiskThatItsAuthorResolved(t *testing.T) {
	risk := func(id review.RiskID) review.RiskFlag { return review.RiskFlag{ID: id, Source: review.RiskFromScout} }
	threads := []Thread{
		{Risk: "r1", ResolvedBy: ResolverAuthor}, {Risk: "r2"}, {Risk: "r2", ResolvedBy: ResolverAuthor},
		{Risk: "r3", ResolvedBy: ResolverPerson}, {Risk: "r4", ResolvedBy: ResolverProgram}, {Finding: "r5", ResolvedBy: ResolverAuthor},
	}

	resolved := risksResolvedByAuthor([]review.RiskFlag{risk("r1"), risk("r2"), risk("r3"), risk("r4"), risk("r5"), {Source: review.RiskFromRules}}, threads)

	assert.Equal(t, map[review.RiskID]bool{"r1": true}, resolved)
}

func TestReopenRisks_ARiskWhoseAuthorResolvedItsThreadIsReopenedOnlyWhileItIsKnownToStand(t *testing.T) {
	risk := func(id review.RiskID) review.RiskFlag { return review.RiskFlag{ID: id, Source: review.RiskFromScout} }
	c := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), 1_000_000)
	r := &reviewing{
		carriedRisks:          []review.RiskFlag{risk("unchanged"), risk("unjudged"), risk("unresolved"), {Source: review.RiskFromRules}},
		unjudged:              []review.RiskFlag{risk("unjudged")},
		planned:               declare.Planned{Risks: []review.RiskFlag{risk("again"), {Source: review.RiskFromScout, RecursOf: "settled"}, risk("unresolved again")}},
		risksResolvedByAuthor: map[review.RiskID]bool{"unchanged": true, "unjudged": true, "again": true, "settled": true},
	}

	c.reopenRisks(t.Context(), r)

	reopened := map[review.RiskID]review.RiskReopen{}
	for _, risk := range slices.Concat(r.carriedRisks, r.planned.Risks) {
		if risk.Reopen != "" {
			reopened[cmp.Or(risk.ID, risk.RecursOf)] = risk.Reopen
		}
	}
	assert.Equal(t, map[review.RiskID]review.RiskReopen{"unchanged": review.RiskReopenUnchanged, "again": review.RiskReopenRaisedAgain}, reopened)
}

func TestCountResolvedRisks_OnlyAPersonOtherThanTheAuthorSettlesARisk(t *testing.T) {
	open := scoutRisk("It drops w.")
	open.ID = "r1"
	fromRules := review.RiskFlag{Source: review.RiskFromRules, Reason: "worked out afresh"}
	resolved := func(by Resolver) Thread { return Thread{Risk: open.ID, ResolvedBy: by, Name: "someone"} }
	for name, tc := range map[string]struct {
		threads []Thread
		settles bool
	}{
		"a person":                  {[]Thread{resolved(ResolverPerson)}, true},
		"the author":                {[]Thread{resolved(ResolverAuthor)}, false},
		"a program":                 {[]Thread{resolved(ResolverProgram)}, false},
		"a person, on a later one":  {[]Thread{resolved(""), resolved(ResolverPerson)}, false},
		"a person, on a finding's":  {[]Thread{{Finding: "e1", ResolvedBy: ResolverPerson}}, false},
		"there is no thread for it": {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			c := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), 1_000_000)
			r := &reviewing{request: Request{Change: change, Threads: tc.threads}, earlierRisks: []review.RiskFlag{fromRules, open}}

			c.countResolvedRisks(t.Context(), r)

			if tc.settles {
				assert.Equal(t, []review.RiskFlag{fromRules}, r.earlierRisks)
				assert.Equal(t, []review.ClosedRisk{{Risk: open, Cause: review.RiskResolvedByPerson, By: "someone", At: head}}, r.closedRisks)
			} else {
				assert.Equal(t, []review.RiskFlag{fromRules, open}, r.earlierRisks)
				assert.Empty(t, r.closedRisks)
			}
		})
	}
}

// One raised again is known by the risk that raised it, open or closed, and one
// that no longer stands can be raised as new.
func TestSettled_IsWhatIsNotToBeRaisedAgain(t *testing.T) {
	closed := func(id, recursOf review.RiskID, cause review.RiskClosureCause) review.ClosedRisk {
		return review.ClosedRisk{Risk: review.RiskFlag{ID: id, RecursOf: recursOf}, Cause: cause}
	}
	r := &reviewing{
		earlierRisks: []review.RiskFlag{{ID: "r4", RecursOf: "r1"}},
		closedRisks: []review.ClosedRisk{closed("r1", "", review.RiskResolvedByPerson), closed("r2", "", review.RiskResolvedByPerson),
			closed("r3", "r2", review.RiskResolvedByPerson), closed("r5", "", review.RiskNoLongerStands)},
	}

	settled := r.settled()

	require.Len(t, settled, 1)
	assert.Equal(t, review.RiskID("r3"), settled[0].Risk.ID)
}

// The merge base may have moved, and either earlier revision may be gone.
func TestCarryRisksIntoWhole_ARiskStandsOnlyWhileItsLinesAreUnchangedAndInTheChange(t *testing.T) {
	const earlierBase = review.Revision("5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e")
	onOrders := review.CodeRef{Path: "app/orders.py", StartLine: 2, EndLine: 2}
	removed := review.CodeRef{Path: "app/orders.py", StartLine: 2, EndLine: 2, At: review.SideMergeBase}
	atLine := func(ref review.CodeRef, line int) review.CodeRef {
		ref.StartLine, ref.EndLine = line, line
		return ref
	}
	added := review.Hunk{Path: "app/orders.py", NewStart: 1, NewLines: 1}
	edited := review.Hunk{Path: "app/orders.py", OldStart: 2, OldLines: 1, NewStart: 2, NewLines: 1}
	same := &review.Fingerprints{Reviewed: []review.Revision{earlierHead}, Files: map[string]review.Fingerprint{"app/orders.py": {Value: "o"}}}
	shifted := editOrders
	shifted.OldStart, shifted.NewStart = editOrders.OldStart+1, editOrders.NewStart+1
	for name, tc := range map[string]struct {
		cites, now review.CodeRef
		moved      []review.Hunk
		gone       bool
		recorded   *review.Fingerprints
		atBase     []review.Hunk
		baseGone   bool
		hunks      []review.Hunk
		stands     bool
	}{
		"a line added above it":                   {cites: onOrders, now: atLine(onOrders, 3), moved: []review.Hunk{added}, hunks: []review.Hunk{shifted}, stands: true},
		"its line edited":                         {cites: onOrders, now: onOrders, moved: []review.Hunk{edited}, hunks: []review.Hunk{editOrders}},
		"the target took it in":                   {cites: onOrders, now: onOrders, hunks: []review.Hunk{addY}},
		"the earlier head gone, its file same":    {cites: onOrders, now: onOrders, gone: true, recorded: same, hunks: []review.Hunk{editOrders}, stands: true},
		"the earlier head gone, nothing kept":     {cites: onOrders, now: onOrders, gone: true, hunks: []review.Hunk{editOrders}},
		"lines it removed, moved down the base":   {cites: removed, now: atLine(removed, 3), atBase: []review.Hunk{added}, hunks: []review.Hunk{shifted}, stands: true},
		"lines it removed, edited at the base":    {cites: removed, now: removed, atBase: []review.Hunk{edited}, hunks: []review.Hunk{editOrders}},
		"lines it removed, the earlier base gone": {cites: removed, now: removed, baseGone: true, hunks: []review.Hunk{editOrders}},
	} {
		t.Run(name, func(t *testing.T) {
			reader := repository.NewMockReader(t)
			resolves := func(from, to review.Revision, gone bool, moved []review.Hunk) {
				if gone {
					reader.EXPECT().Resolve(mock.Anything, string(from)).Return("", repository.ErrUnknownRef).Once()
					return
				}
				reader.EXPECT().Resolve(mock.Anything, string(from)).Return(from, nil).Once()
				reader.EXPECT().Hunks(mock.Anything, from, to).Return(moved, nil).Once()
			}
			before := movedOn()
			resolves(earlierHead, head, tc.gone, tc.moved)
			if tc.baseGone || len(tc.atBase) > 0 {
				before.MergeBase = earlierBase
				resolves(earlierBase, change.Standing.MergeBase, tc.baseGone, tc.atBase)
			}
			c := newConvener(t, NewMockRunner(t), reader, 1_000_000)
			previous := previousOf(before)
			previous.Fingerprints = tc.recorded
			r := &reviewing{request: Request{Change: change, Previous: previous}, hunks: tc.hunks, fingerprints: map[string]string{"app/orders.py": "o"},
				earlierRisks: []review.RiskFlag{{Source: review.RiskFromRules, Reason: "worked out afresh"}, scoutRisk("It drops w.", tc.cites)}}

			require.NoError(t, c.carryRisksIntoWhole(t.Context(), r))

			want := []review.RiskFlag{scoutRisk("It drops w.", tc.now)}
			if tc.stands {
				assert.Equal(t, want, r.carriedRisks)
				assert.Empty(t, r.risksToJudge)
			} else {
				assert.Empty(t, r.carriedRisks)
				assert.Equal(t, want, r.risksToJudge)
			}
		})
	}
}

// Nothing is silently lost: with no Scout to judge it again, a risk stands.
func TestUnplanned_ARiskNobodyJudgedAgainStands(t *testing.T) {
	c := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), 1_000_000)
	stands, changed := scoutRisk("It drops w."), scoutRisk("It adds x.")
	r := &reviewing{request: Request{Change: change}, carriedRisks: []review.RiskFlag{stands}, risksToJudge: []review.RiskFlag{changed}}

	c.unplanned(t.Context(), r, "the Scout ran out", "the Scout did not plan the narrowed review")

	assert.Equal(t, []review.RiskFlag{stands, changed}, r.carriedRisks)
	assert.Empty(t, r.risksToJudge)
}
