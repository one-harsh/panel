package convener

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
)

const earlierHead review.Revision = "0a1b2c3d4e5f"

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
		Closure:   &review.Closure{Cause: review.ClosureFixed, At: earlierHead},
	}
)

func previousOf(standing review.Standing, findings ...review.Finding) *review.Artifact {
	return &review.Artifact{
		Version:  review.ArtifactVersion,
		Change:   review.Change{Repository: change.Repository, Standing: standing},
		Findings: findings,
	}
}

func movedOn() review.Standing {
	return review.Standing{Head: earlierHead, MergeBase: base, Target: "main"}
}

func loggedConvener(t *testing.T, reader repository.Reader) (*Convener, *bytes.Buffer) {
	t.Helper()
	var out bytes.Buffer
	logger, err := logging.New(logging.Config{Output: &out})
	require.NoError(t, err)
	c := newConvener(t, NewMockRunner(t), reader, 1_000_000)
	c.logger = logger
	return c, &out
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
		"no lens":          {with(finding(func(f *review.Finding) { f.Lens = "" })), "0a1b2c3-p1-correctness-1 has no lens"},
		"no evidence":      {with(finding(func(f *review.Finding) { f.Quotes = nil })), "0a1b2c3-p1-correctness-1 rests on no evidence"},
		"another severity": {with(finding(func(f *review.Finding) { f.Severity = "minor" })), `has a severity Panel does not know, "minor"`},
		"lines with no path": {with(finding(func(f *review.Finding) { f.Anchor = review.Anchor{Kind: review.AnchorLines, StartLine: 1, EndLine: 2} })),
			"is anchored to lines without a path, or with a start after its end"},
		"a file with no path": {with(finding(func(f *review.Finding) { f.Anchor = review.Anchor{Kind: review.AnchorFile} })), "is anchored to no path"},
		"another anchor":      {with(finding(func(f *review.Finding) { f.Anchor.Kind = "commit" })), `has an anchor Panel does not know, "commit"`},
		"another closure": {with(finding(func(f *review.Finding) { f.Closure = &review.Closure{Cause: "ignored"} })),
			`is closed with a cause Panel does not know, "ignored"`},
	} {
		t.Run(name, func(t *testing.T) {
			c := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), 1_000_000)

			_, err := c.Review(t.Context(), Request{Change: change, BaseRevision: base, Previous: tc.previous})

			assert.ErrorIs(t, err, ErrPrevious)
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

// Every case carries the findings, since the whole change is examined anyway;
// which case held is logged.
func TestCarry_SaysHowThePreviousReviewRelatesToThisOne(t *testing.T) {
	for name, tc := range map[string]struct {
		earlier  review.Standing
		inRepo   bool
		ancestor bool
		reason   string
	}{
		"the change has not moved":     {earlier: standing, reason: "the change has not moved since"},
		"another target":               {earlier: review.Standing{Head: earlierHead, MergeBase: base, Target: "release"}, reason: "it was of another target"},
		"a moved merge base":           {earlier: review.Standing{Head: earlierHead, MergeBase: "older", Target: "main"}, reason: "the merge base moved"},
		"a head this checkout lacks":   {earlier: movedOn(), reason: "its head is not in this checkout"},
		"a head not in the history":    {earlier: movedOn(), inRepo: true, reason: "the change's history was rewritten"},
		"a head the change moved from": {earlier: movedOn(), inRepo: true, ancestor: true, reason: "the change moved on from its head"},
	} {
		t.Run(name, func(t *testing.T) {
			reader := repository.NewMockReader(t)
			if tc.earlier == movedOn() {
				if tc.inRepo {
					reader.EXPECT().Resolve(mock.Anything, string(earlierHead)).Return(earlierHead, nil).Once()
					reader.EXPECT().IsAncestor(mock.Anything, earlierHead, head).Return(tc.ancestor, nil).Once()
				} else {
					reader.EXPECT().Resolve(mock.Anything, string(earlierHead)).Return("", repository.ErrUnknownRef).Once()
				}
			}
			c, out := loggedConvener(t, reader)

			carried, err := c.carry(t.Context(), Request{Change: change, Previous: previousOf(tc.earlier, earlierOpen, earlierFixed)})

			require.NoError(t, err)
			assert.Equal(t, []review.Finding{earlierOpen, earlierFixed}, carried, "every earlier finding, each closure intact")
			var entry map[string]any
			require.NoError(t, json.Unmarshal(out.Bytes(), &entry))
			assert.Equal(t, "previous review carried", entry["msg"])
			assert.Equal(t, tc.reason, entry[logging.KeyReason])
			assert.Equal(t, string(tc.earlier.Head), entry[logging.KeyPreviousHead])
			assert.EqualValues(t, 2, entry[logging.KeyCarried])
		})
	}
}

func TestCarry_NoPreviousReviewCarriesNothing(t *testing.T) {
	c := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), 1_000_000)

	carried, err := c.carry(t.Context(), Request{Change: change})

	require.NoError(t, err)
	assert.Nil(t, carried)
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

			_, err := c.carry(t.Context(), Request{Change: change, Previous: previousOf(movedOn(), earlierOpen)})

			assert.ErrorIs(t, err, gone)
			assert.NotErrorIs(t, err, ErrPrevious)
		})
	}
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
	closed := func(cause review.ClosureCause) *review.Closure { return &review.Closure{Cause: cause, At: earlierHead} }
	carried := []review.Finding{
		at("open-lines", lines, nil),
		at("open-renamed-file", review.Anchor{Kind: review.AnchorFile, Path: "app/price.py"}, nil),
		at("open-change", review.Anchor{Kind: review.AnchorChange}, nil),
		at("open-elsewhere", review.Anchor{Kind: review.AnchorFile, Path: "proto/x.proto"}, nil),
		at("fixed", lines, closed(review.ClosureFixed)),
		at("withdrawn", lines, closed(review.ClosureWithdrawn)),
		at("accepted", lines, closed(review.ClosureAccepted)),
		at("resolved", review.Anchor{Kind: review.AnchorChange}, closed(review.ClosureResolvedByPerson)),
	}

	var shown []review.FindingID
	for _, finding := range earlierIn(partition, carried) {
		shown = append(shown, finding.ID)
	}

	assert.Equal(t, []review.FindingID{"open-lines", "open-renamed-file", "open-change", "withdrawn", "accepted", "resolved"}, shown)
}

// Carried findings stand as findings of this review: the open one with the
// repeat the Synthesizer merged into it, keeping its id and place, and the
// closed one as it was, which no persona is shown.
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
	assert.NotContains(t, text, string(earlierFixed.ID))
	assert.Equal(t, synthesizerTokens+3*synthesizerTokensPerFinding, given.Budget.Tokens, "the earlier open finding counts toward the budget")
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
	assert.NoError(t, intact([]review.Finding{earlierOpen}, []review.Finding{blocking}, []review.Finding{joined}))
	assert.NoError(t, intact([]review.Finding{earlierOpen}, []review.Finding{blocking}, []review.Finding{earlierOpen, blocking}))

	// An earlier finding merged before keeps the members it already holds.
	before := review.Origin{ID: "0a1b2c3-p1-security-1", Lens: review.LensSecurity, Severity: review.SeverityAdvisory,
		Anchor: review.Anchor{Kind: review.AnchorChange}, Substance: review.Substance{Problem: "s", Impact: "i", Remedy: "r"}}
	mergedBefore := earlierOpen
	mergedBefore.MergedFrom = []review.Origin{origin(earlierOpen), before}
	again := mergedBefore
	again.MergedFrom = []review.Origin{origin(earlierOpen), before, origin(advisory)}
	assert.NoError(t, intact([]review.Finding{mergedBefore}, []review.Finding{advisory}, []review.Finding{again}))
	assert.NoError(t, intact([]review.Finding{mergedBefore}, []review.Finding{advisory}, []review.Finding{mergedBefore, advisory}))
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
	} {
		t.Run(name, func(t *testing.T) {
			assert.ErrorContains(t, intact(tc.earlier, []review.Finding{blocking}, tc.reviewed), tc.want)
		})
	}
}
