package declare

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/review"
)

var (
	negativeQuantity = review.Finding{
		ID: "p1-correctness-1", Lens: review.LensCorrectness, Severity: review.SeverityAdvisory,
		Anchor:    review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 5, EndLine: 7},
		Substance: review.Substance{Problem: "A negative quantity is priced.", Impact: "Totals go negative.", Remedy: "Reject it."},
		Citations: []review.CodeRef{{Path: "app/orders.py", StartLine: 5, EndLine: 7}},
	}
	truncates = review.Finding{
		ID: "p1-correctness-2", Lens: review.LensCorrectness, Severity: review.SeverityAdvisory,
		Anchor:    review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 6, EndLine: 6},
		Substance: review.Substance{Problem: "The discount truncates.", Impact: "Prices are off by a unit.", Remedy: "Round."},
		Citations: []review.CodeRef{{Path: "app/orders.py", StartLine: 6, EndLine: 6}},
	}
	credit = review.Finding{
		ID: "p1-security-1", Lens: review.LensSecurity, Severity: review.SeverityBlocking,
		Anchor:    review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 4, EndLine: 6},
		Substance: review.Substance{Problem: "A buyer can order minus ten.", Impact: "The order credits them.", Remedy: "Refuse quantities below one."},
		Citations: []review.CodeRef{{Path: "app/orders.py", StartLine: 4, EndLine: 6}, {Path: "app/orders.py", StartLine: 5, EndLine: 7}},
		Quotes:    []review.Quote{{Source: review.QuoteDescription, Text: "any quantity"}},
	}
	untested = review.Finding{
		ID: "p1-tests-1", Lens: review.LensTests, Severity: review.SeverityAdvisory,
		Anchor:    review.Anchor{Kind: review.AnchorFile, Path: "tests/test_orders.py"},
		Substance: review.Substance{Problem: "Ten itself is not tested.", Impact: "The threshold can move.", Remedy: "Test ten."},
		Citations: []review.CodeRef{{Path: "tests/test_orders.py", StartLine: 1, EndLine: 4}},
	}
	undescribed = review.Finding{
		ID: "p1-intent_and_scope-1", Lens: review.LensIntentAndScope, Severity: review.SeverityAdvisory,
		Anchor:    review.Anchor{Kind: review.AnchorChange},
		Substance: review.Substance{Problem: "The service is not described.", Impact: "It is missed.", Remedy: "Describe it."},
		Quotes:    []review.Quote{{Source: review.QuoteDescription, Text: "a discount"}},
	}
	alsoUndescribed = review.Finding{
		ID: "p2-intent_and_scope-1", Lens: review.LensIntentAndScope, Severity: review.SeverityAdvisory,
		Anchor:    review.Anchor{Kind: review.AnchorChange},
		Substance: review.Substance{Problem: "The schema change is not described.", Impact: "It is missed.", Remedy: "Describe it."},
		Quotes:    []review.Quote{{Source: review.QuoteDescription, Text: "a discount"}},
	}
)

func newSynthesis() *Synthesis {
	return NewSynthesis(nil, []review.Finding{negativeQuantity, truncates, credit, untested, undescribed, alsoUndescribed}, nil, logging.Nop())
}

func submitReview(t *testing.T, s *Synthesis, submitted submittedReview) (string, error) {
	t.Helper()
	input, err := json.Marshal(submitted)
	require.NoError(t, err)
	return s.SubmitReview().Run(t.Context(), input)
}

func TestSubmitReview_BuildsEachMergeFromItsLeadAndKeepsEveryMemberWhole(t *testing.T) {
	s := newSynthesis()

	accepted, err := submitReview(t, s, submittedReview{
		Merges: []submittedMerge{
			{Findings: []review.FindingID{"p1-security-1", "p1-correctness-1"}, Lead: "p1-correctness-1"},
			{Findings: []review.FindingID{"p1-intent_and_scope-1", "p2-intent_and_scope-1"}, Lead: "p2-intent_and_scope-1"},
		},
		Summary: "One missing check lets a buyer credit themselves; fix it first.",
	})

	require.NoError(t, err)
	assert.Equal(t, "Accepted: p1-correctness-1 also holds p1-security-1; p2-intent_and_scope-1 also holds p1-intent_and_scope-1.", accepted)
	reviewed := s.Reviewed()
	assert.True(t, reviewed.Finished)
	assert.Equal(t, "One missing check lets a buyer credit themselves; fix it first.", reviewed.Summary)
	require.Len(t, reviewed.Findings, 4)

	missingCheck := reviewed.Findings[0]
	assert.Equal(t, review.FindingID("p1-correctness-1"), missingCheck.ID)
	assert.Equal(t, review.LensCorrectness, missingCheck.Lens)
	assert.Equal(t, review.SeverityBlocking, missingCheck.Severity, "the highest severity among the members")
	assert.Equal(t, negativeQuantity.Anchor, missingCheck.Anchor)
	assert.Equal(t, negativeQuantity.Substance, missingCheck.Substance)
	assert.Equal(t, []review.CodeRef{{Path: "app/orders.py", StartLine: 5, EndLine: 7}, {Path: "app/orders.py", StartLine: 4, EndLine: 6}}, missingCheck.Citations)
	assert.Equal(t, credit.Quotes, missingCheck.Quotes)
	assert.Equal(t, []review.Origin{
		{ID: "p1-correctness-1", Lens: review.LensCorrectness, Severity: review.SeverityAdvisory, Anchor: negativeQuantity.Anchor, Substance: negativeQuantity.Substance},
		{ID: "p1-security-1", Lens: review.LensSecurity, Severity: review.SeverityBlocking, Anchor: credit.Anchor, Substance: credit.Substance},
	}, missingCheck.MergedFrom)

	assert.Equal(t, truncates, reviewed.Findings[1])
	assert.Equal(t, untested, reviewed.Findings[2])
	assert.Equal(t, review.FindingID("p2-intent_and_scope-1"), reviewed.Findings[3].ID)
	assert.Equal(t, review.SeverityAdvisory, reviewed.Findings[3].Severity)
	assert.Equal(t, undescribed.Quotes, reviewed.Findings[3].Quotes)
}

func TestSubmitReview_AMergeAcrossPlacesSitsAtItsLeadsAndKeepsEachMembers(t *testing.T) {
	s := newSynthesis()

	_, err := submitReview(t, s, submittedReview{
		Merges:  []submittedMerge{{Findings: []review.FindingID{"p1-intent_and_scope-1", "p1-tests-1", "p1-correctness-2"}, Lead: "p1-correctness-2"}},
		Summary: "One issue, seen from two files and the change as a whole.",
	})

	require.NoError(t, err)
	reviewed := s.Reviewed().Findings
	require.Len(t, reviewed, 4)
	assert.Equal(t, truncates.Anchor, reviewed[1].Anchor)
	var places []review.Anchor
	for _, origin := range reviewed[1].MergedFrom {
		places = append(places, origin.Anchor)
	}
	assert.Equal(t, []review.Anchor{truncates.Anchor, untested.Anchor, undescribed.Anchor}, places)
}

func TestSubmitReview_WithoutMergesKeepsEveryFindingAsItWas(t *testing.T) {
	s := newSynthesis()

	accepted, err := submitReview(t, s, submittedReview{Summary: "Six separate issues."})

	require.NoError(t, err)
	assert.Equal(t, "Accepted: no findings merged.", accepted)
	assert.Equal(t, []review.Finding{negativeQuantity, truncates, credit, untested, undescribed, alsoUndescribed}, s.Reviewed().Findings)
}

func TestSubmitReview_RefusesAReviewItCannotAcceptAndSaysWhy(t *testing.T) {
	for name, tc := range map[string]struct {
		merge  submittedMerge
		reason string
	}{
		"an unknown finding": {submittedMerge{Findings: []review.FindingID{"p1-correctness-1", "p9-tests-1"}, Lead: "p1-correctness-1"},
			`merge 1 names "p9-tests-1", which is not a finding`},
		"a finding named twice": {submittedMerge{Findings: []review.FindingID{"p1-correctness-1", "p1-correctness-1"}, Lead: "p1-correctness-1"},
			"merge 1 names p1-correctness-1 twice"},
		"one finding": {submittedMerge{Findings: []review.FindingID{"p1-correctness-1"}, Lead: "p1-correctness-1"},
			"merge 1 holds fewer than two findings"},
		"a lead outside the merge": {submittedMerge{Findings: []review.FindingID{"p1-correctness-1", "p1-security-1"}, Lead: "p1-tests-1"},
			`merge 1's lead "p1-tests-1" is not one of its findings`},
		"a lead about the whole change over one at lines": {submittedMerge{Findings: []review.FindingID{"p1-intent_and_scope-1", "p1-correctness-1"}, Lead: "p1-intent_and_scope-1"},
			"merge 1's lead p1-intent_and_scope-1 is about the change as a whole: name one of its findings that points at lines or a file"},
		"a lead about the whole change over one at a file": {submittedMerge{Findings: []review.FindingID{"p1-intent_and_scope-1", "p1-tests-1"}, Lead: "p1-intent_and_scope-1"},
			"merge 1's lead p1-intent_and_scope-1 is about the change as a whole: name one of its findings that points at lines or a file"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSynthesis()

			_, err := submitReview(t, s, submittedReview{Merges: []submittedMerge{tc.merge}, Summary: "s"})

			require.Error(t, err)
			assert.Contains(t, err.Error(), "- "+tc.reason)
			assert.False(t, s.Finished())
		})
	}
}

func TestSubmitReview_LinksANewFindingToTheClosedOneWhoseIssueItRaisesAgain(t *testing.T) {
	closed := negativeQuantity
	closed.ID, closed.Closure = "0a1b2c3-p1-correctness-1", &review.Closure{Cause: review.ClosureFixed}
	s := NewSynthesis(nil, []review.Finding{negativeQuantity, truncates, credit, untested}, []review.Finding{closed}, logging.Nop())

	_, err := submitReview(t, s, submittedReview{
		Merges:      []submittedMerge{{Findings: []review.FindingID{"p1-correctness-1", "p1-security-1"}, Lead: "p1-security-1"}},
		RaisedAgain: []submittedAgain{{Finding: "p1-security-1", Closed: closed.ID}, {Finding: "p1-tests-1", Closed: closed.ID}},
		Summary:     "A buyer can order minus ten again.",
	})

	require.NoError(t, err)
	links := map[review.FindingID]review.FindingID{}
	for _, finding := range s.Reviewed().Findings {
		links[finding.ID] = finding.RecursOf
	}
	assert.Equal(t, map[review.FindingID]review.FindingID{"p1-security-1": closed.ID, "p1-tests-1": closed.ID, "p1-correctness-2": ""}, links)
}

func TestSubmitReview_RefusesALinkItCannotAcceptAndSaysWhy(t *testing.T) {
	const open, closed = review.FindingID("0a1b2c3-p1-correctness-1"), review.FindingID("0a1b2c3-p1-security-1")
	earlier, withdrawn, remains := negativeQuantity, credit, undescribed
	earlier.ID, withdrawn.ID, remains.RemainsOf = open, closed, closed
	merges := []submittedMerge{{Findings: []review.FindingID{"p1-correctness-2", "p1-tests-1"}, Lead: "p1-correctness-2"}}
	mergedWithRemains := []submittedMerge{{Findings: []review.FindingID{"p1-correctness-2", remains.ID}, Lead: "p1-correctness-2"}}
	for name, tc := range map[string]struct {
		merges []submittedMerge
		again  []submittedAgain
		reason string
	}{
		"an unknown finding": {nil, []submittedAgain{{"p9-tests-1", closed}}, `raised_again 1 names "p9-tests-1", which is not a finding of this review`},
		"a finding still open from an earlier review": {nil, []submittedAgain{{open, closed}},
			"raised_again 1 names 0a1b2c3-p1-correctness-1, an earlier finding still open: only a new finding raises an issue again"},
		"a finding that does not lead its merge": {merges, []submittedAgain{{"p1-tests-1", closed}}, "raised_again 1 names p1-tests-1, which merge 1 holds: name that merge's lead"},
		"a finding named twice":                  {nil, []submittedAgain{{"p1-tests-1", closed}, {"p1-tests-1", closed}}, "raised_again 2 names p1-tests-1, which raised_again already names"},
		"a finding that is not closed":           {nil, []submittedAgain{{"p1-tests-1", open}}, `raised_again 1 names "0a1b2c3-p1-correctness-1" as closed, which is not a closed finding`},
		"what remains of the closed one":         {nil, []submittedAgain{{remains.ID, closed}}, "holds what remains of 0a1b2c3-p1-security-1, a different issue"},
		"a merge holding what remains of it":     {mergedWithRemains, []submittedAgain{{"p1-correctness-2", closed}}, "holds what remains of 0a1b2c3-p1-security-1, a different issue"},
		"a closed finding merged": {[]submittedMerge{{Findings: []review.FindingID{closed, "p1-tests-1"}, Lead: "p1-tests-1"}}, nil,
			"merge 1 names 0a1b2c3-p1-security-1, which is closed: name it in raised_again instead"},
	} {
		t.Run(name, func(t *testing.T) {
			s := NewSynthesis([]review.Finding{earlier}, []review.Finding{truncates, untested, remains}, []review.Finding{withdrawn}, logging.Nop())

			_, err := submitReview(t, s, submittedReview{Merges: tc.merges, RaisedAgain: tc.again, Summary: "s"})

			assert.ErrorContains(t, err, tc.reason)
			assert.False(t, s.Finished())
		})
	}
}

func TestSubmitReview_RefusesALongSummary(t *testing.T) {
	s := newSynthesis()

	_, err := submitReview(t, s, submittedReview{Summary: words(251)})

	require.ErrorContains(t, err, "- summary has 251 words, and the most is 250")
	assert.False(t, s.Finished())
}

func TestSubmitReview_RefusesAFindingHeldByTwoMergesAndAnEmptySummaryAtOnce(t *testing.T) {
	s := newSynthesis()

	_, err := submitReview(t, s, submittedReview{
		Merges: []submittedMerge{
			{Findings: []review.FindingID{"p1-correctness-1", "p1-security-1"}, Lead: "p1-security-1"},
			{Findings: []review.FindingID{"p1-correctness-2", "p1-security-1"}, Lead: "p1-correctness-2"},
		},
		Summary: " ",
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "- summary is empty\n")
	assert.Contains(t, err.Error(), "- merge 2 names p1-security-1, which merge 1 already holds\n")
}

func TestSubmitReview_LogsEachRefusalWithItsProblems(t *testing.T) {
	var out bytes.Buffer
	logger, err := logging.New(logging.Config{Output: &out})
	require.NoError(t, err)
	s := NewSynthesis(nil, []review.Finding{negativeQuantity}, nil, logger)

	_, err = submitReview(t, s, submittedReview{Merges: []submittedMerge{{Findings: []review.FindingID{"x"}, Lead: "y"}}})

	require.Error(t, err)
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	problems := strings.Count(err.Error(), "\n- ")
	require.Len(t, lines, 1+problems)
	var entry map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &entry))
	assert.Equal(t, "review refused", entry["msg"])
	assert.EqualValues(t, problems, entry[logging.KeyProblems])
	var reasons []string
	for _, line := range lines[1:] {
		var each map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &each))
		assert.Equal(t, "review refused for", each["msg"])
		assert.Equal(t, "warn", each["level"], "shown at the level Panel logs by default")
		reasons = append(reasons, each[logging.KeyReason].(string))
	}
	told, _, _ := strings.Cut(strings.SplitN(err.Error(), "\n- ", 2)[1], "\nSubmit it again")
	assert.Equal(t, strings.Split(told, "\n- "), reasons, "every reason the Synthesizer was told, once each")
}

func TestSubmitReview_IsTheLastCall(t *testing.T) {
	s := newSynthesis()
	_, err := submitReview(t, s, submittedReview{Summary: "s"})
	require.NoError(t, err)

	_, err = submitReview(t, s, submittedReview{Summary: "again"})

	require.ErrorIs(t, err, errFinished)
	assert.Equal(t, "s", s.Reviewed().Summary)
}

func TestSubmitReview_RefusesInputItCannotRead(t *testing.T) {
	_, err := newSynthesis().SubmitReview().Run(t.Context(), json.RawMessage(`{"summary":3}`))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "the input is not what submit_review takes")
}

// A finding keeps one identity across the reviews of its change: a new
// finding merged with an earlier one joins it as a member.
func TestSubmitReview_ANewFindingJoinsTheEarlierOneItRepeats(t *testing.T) {
	earlier := credit
	earlier.ID = "0a1b2c3-p1-security-1"
	earlier.Severity = review.SeverityAdvisory
	earlier.MergedFrom = []review.Origin{
		{ID: earlier.ID, Lens: review.LensSecurity, Severity: review.SeverityAdvisory, Anchor: credit.Anchor, Substance: credit.Substance, RaisedAt: "0a1b2c3"},
		{ID: "0a1b2c3-p1-tests-1", Lens: review.LensTests, Severity: review.SeverityAdvisory, Anchor: credit.Anchor, Substance: untested.Substance, RaisedAt: "0a1b2c3"},
	}
	joining := negativeQuantity
	joining.RaisedAt = "4d5e6f7"
	s := NewSynthesis([]review.Finding{earlier}, []review.Finding{joining, truncates}, nil, logging.Nop())

	_, err := submitReview(t, s, submittedReview{
		Merges:  []submittedMerge{{Findings: []review.FindingID{"p1-correctness-1", earlier.ID}, Lead: earlier.ID}},
		Summary: "A buyer can still order minus ten.",
	})

	require.NoError(t, err)
	reviewed := s.Reviewed().Findings
	require.Len(t, reviewed, 2)
	assert.Equal(t, earlier.ID, reviewed[0].ID, "the earlier finding keeps its id and its place")
	assert.Equal(t, earlier.Substance, reviewed[0].Substance)
	assert.Equal(t, append(slices.Clone(earlier.MergedFrom), review.Origin{
		ID: "p1-correctness-1", Lens: review.LensCorrectness, Severity: review.SeverityAdvisory, Anchor: negativeQuantity.Anchor, Substance: negativeQuantity.Substance, RaisedAt: "4d5e6f7",
	}), reviewed[0].MergedFrom, "the members it held before stay, each as it was raised")
	assert.Equal(t, truncates, reviewed[1])
}

func TestSubmitReview_AnEarlierFindingAboutTheWholeChangeStillLeads(t *testing.T) {
	earlier := undescribed
	earlier.ID = "0a1b2c3-p1-intent_and_scope-1"
	s := NewSynthesis([]review.Finding{earlier}, []review.Finding{negativeQuantity}, nil, logging.Nop())

	_, err := submitReview(t, s, submittedReview{
		Merges:  []submittedMerge{{Findings: []review.FindingID{"p1-correctness-1", earlier.ID}, Lead: earlier.ID}},
		Summary: "The service is still not described.",
	})

	require.NoError(t, err)
	require.Len(t, s.Reviewed().Findings, 1)
	assert.Equal(t, earlier.ID, s.Reviewed().Findings[0].ID)
	assert.Equal(t, earlier.Anchor, s.Reviewed().Findings[0].Anchor)
}

func TestSubmitReview_RefusesAMergeThatOutranksOrJoinsEarlierFindings(t *testing.T) {
	earlier := negativeQuantity
	earlier.ID = "0a1b2c3-p1-correctness-1"
	alsoEarlier := truncates
	alsoEarlier.ID = "0a1b2c3-p1-correctness-2"
	for name, tc := range map[string]struct {
		merge  submittedMerge
		reason string
	}{
		"a new lead": {submittedMerge{Findings: []review.FindingID{earlier.ID, "p1-security-1"}, Lead: "p1-security-1"},
			"merge 1's lead must be 0a1b2c3-p1-correctness-1, the earlier finding it joins"},
		"two earlier findings": {submittedMerge{Findings: []review.FindingID{earlier.ID, alsoEarlier.ID, "p1-security-1"}, Lead: earlier.ID},
			"merge 1 joins the earlier findings 0a1b2c3-p1-correctness-1, 0a1b2c3-p1-correctness-2; an earlier finding never merges with another"},
	} {
		t.Run(name, func(t *testing.T) {
			s := NewSynthesis([]review.Finding{earlier, alsoEarlier}, []review.Finding{credit}, nil, logging.Nop())

			_, err := submitReview(t, s, submittedReview{Merges: []submittedMerge{tc.merge}, Summary: "s"})

			require.Error(t, err)
			assert.Contains(t, err.Error(), "- "+tc.reason)
			assert.False(t, s.Finished())
		})
	}
}
