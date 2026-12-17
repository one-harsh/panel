package herald

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/surface"
)

var (
	started = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	cost    = 0.0123

	advisory = review.Finding{
		ID: "p2-tests-1", Lens: review.LensTests, Severity: review.SeverityAdvisory,
		Anchor:    review.Anchor{Kind: review.AnchorChange},
		Substance: review.Substance{Problem: "Nothing tests Y.", Impact: "Y can break unseen.", Remedy: "Test Y."},
	}
	merged = review.Finding{
		ID: "p1-correctness-1", Lens: review.LensCorrectness, Severity: review.SeverityBlocking,
		Anchor: review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 2, EndLine: 3},
		Substance: review.Substance{Problem: "The amount is not rounded.", Impact: "Totals drift.", Remedy: "Round it.",
			Proposal: "amount = round(price * quantity, 2)\n"},
		MergedFrom: []review.Origin{
			{ID: "p1-correctness-1", Lens: review.LensCorrectness, Severity: review.SeverityAdvisory},
			{ID: "p1-security-1", Lens: review.LensSecurity, Severity: review.SeverityBlocking,
				Substance: review.Substance{Problem: "A buyer can be credited.", Impact: "Money moves the wrong way."}},
		},
	}
)

func artifact() review.Artifact {
	return review.Artifact{
		Plan: review.Plan{Excluded: []review.Exclusion{
			{Hunk: review.Hunk{Path: "gen/x_pb2.py", NewStart: 1, NewLines: 2}, Reason: "generated: protoc"},
			{Hunk: review.Hunk{Path: "gen/x_pb2.py", NewStart: 9, NewLines: 1}, Reason: "generated: protoc"},
		}},
		Findings: []review.Finding{advisory, merged},
		Risks: []review.RiskFlag{
			{Source: review.RiskFromScout, Reason: "Drops the orders table."},
			{Source: review.RiskFromRules, Reason: "gen/x_pb2.py was left out on the Scout's judgement"},
		},
		Coverage: review.Coverage{Shortfalls: []review.Shortfall{
			{Partition: "p2", Lens: review.LensSecurity, Reason: "its budget ran out", Hunks: []review.Hunk{
				{Path: "app/orders.py", NewStart: 1, NewLines: 3}, {Path: "app/orders.py", NewStart: 9, NewLines: 2}, {Path: "app/discount.py", NewStart: 1, NewLines: 4},
			}},
			{Partition: "p2", Lens: review.LensTests, Reason: "its budget ran out", Hunks: []review.Hunk{{Path: "tests/test_orders.py", NewStart: 1, NewLines: 5}}},
			{Partition: "p2", Lens: review.LensTests, Reason: "a claim cited code its lens had not read", Claim: "Y is unused."},
			{Reason: "the Synthesizer did not finish"},
		}},
		RulesNotApplied: []review.RuleNotApplied{{
			File: ".panel.yaml", Rule: "lenses.off: security", Reason: "the operator has not released the security lens, so it examines every change",
		}},
		Verdict: review.Verdict{Outcome: review.OutcomeBlocked, Holds: []review.Outcome{review.OutcomeBlocked, review.OutcomeNeedsPerson, review.OutcomeIncomplete}},
		Summary: "One unrounded amount matters most.",
		Usage: []review.PersonaUsage{
			{Persona: "scout", InputTokens: 10, CacheWriteTokens: 20, CachedTokens: 30, OutputTokens: 40, EstimatedCost: &cost, DurationMillis: 1500},
			{Persona: "specialist", Lens: review.LensSecurity, Partition: "p2", InputTokens: 1, DurationMillis: 500},
		},
		StartedAt:  started,
		FinishedAt: started.Add(28 * time.Second),
	}
}

func published(t *testing.T, a review.Artifact) surface.Publication {
	t.Helper()
	s := surface.NewMockSurface(t)
	var got surface.Publication
	s.EXPECT().Publish(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, p surface.Publication) error {
		got = p
		return nil
	}).Once()
	require.NoError(t, New(s, "", logging.Nop()).Publish(t.Context(), a))
	return got
}

func TestPublish_TheSummarySaysTheVerdictThenWhatBlocksAndNamesEverythingElse(t *testing.T) {
	summary := published(t, artifact()).Summary

	at := -1
	for _, part := range []string{
		"# Blocked\n\nAlso needs a person, incomplete.",
		"One unrounded amount matters most\\.",
		"## Findings\n\n- **Blocking** · Security · `app/orders.py:2–3`: The amount is not rounded\\.\n\n" +
			"1 advisory finding, in its own thread.\n\n",
		"## Risks\n\n- Drops the orders table\\. *— raised by the Scout*\n- gen/x\\_pb2\\.py was left out on the Scout's judgement *— raised by Panel's rules*",
		"## Coverage\n\n- Not fully examined, as its budget ran out: `app/orders.py`, `app/discount.py`, `tests/test_orders.py`\n" +
			"- A finding was set aside, as it cited code that was not read: “Y is unused\\.”\n- The Synthesizer did not finish",
		"## Left out\n\n- `gen/x_pb2.py`: generated: protoc\n\n",
		"## Rules not applied\n\n- `.panel.yaml` asks for `lenses.off: security`: The operator has not released the security lens, so it examines every change.\n\n",
		"Reviewed in 28 seconds, reading 61 tokens (49% from the cache) and writing 40, at a cost not known.",
	} {
		next := strings.Index(summary, part)
		require.Greater(t, next, at, part)
		at = next
	}
	assert.NotContains(t, summary, "p1-correctness-1", "an identifier is Panel's bookkeeping, not the reader's")
	assert.NotContains(t, summary, "Nothing tests Y", "an advisory finding's thread says what it is")
}

func TestPublish_SaysWhatTheReviewCostWhenEveryPersonaIsPriced(t *testing.T) {
	a := artifact()
	a.Usage = a.Usage[:1]
	a.Currency = "$"
	a.FinishedAt = started.Add(7*time.Minute + 12*time.Second)

	assert.True(t, strings.HasSuffix(published(t, a).Summary, "Reviewed in 7.2 minutes, reading 60 tokens (50% from the cache) and writing 40, at an estimated cost of $0.01."))
}

func TestPublish_GivesEachPersonasUsageForAReaderWhoWantsIt(t *testing.T) {
	details := published(t, artifact()).Details

	assert.Equal(t, "Usage per persona", details.Title)
	assert.Equal(t, "| Persona | Fresh | Stored | Reused | Output | Cost | Time |\n|---|---:|---:|---:|---:|---:|---:|\n"+
		"| Scout | 10 | 20 | 30 | 40 | 0.012 | 2 seconds |\n"+
		"| security | 1 | 0 | 0 | 0 | not known | 0 seconds |", details.Body)
}

func TestPublish_SumsEachLensAcrossItsPartitions(t *testing.T) {
	a := artifact()
	half := 0.5
	a.Usage = []review.PersonaUsage{
		{Persona: "specialist", Lens: review.LensCorrectness, Partition: "p1", InputTokens: 1_000, OutputTokens: 10, EstimatedCost: &half, DurationMillis: 60_000},
		{Persona: "specialist", Lens: review.LensTests, Partition: "p1", InputTokens: 5, EstimatedCost: &half},
		{Persona: "specialist", Lens: review.LensCorrectness, Partition: "p2", InputTokens: 234, OutputTokens: 5, EstimatedCost: &half, DurationMillis: 30_000},
	}
	a.Currency = "$"

	assert.Equal(t, "| Persona | Fresh | Stored | Reused | Output | Cost | Time |\n|---|---:|---:|---:|---:|---:|---:|\n"+
		"| correctness | 1,234 | 0 | 0 | 15 | $1.000 | 90 seconds |\n"+
		"| tests | 5 | 0 | 0 | 0 | $0.500 | 0 seconds |", published(t, a).Details.Body)
}

func TestGrouped(t *testing.T) {
	assert.Equal(t, "1,234,567", grouped(1_234_567))
	assert.Equal(t, "999", grouped(999))
}

func TestPublish_EachFindingHasItsThreadBlockingFirstNamingOnlySecurity(t *testing.T) {
	threads := published(t, artifact()).Threads

	require.Len(t, threads, 2)
	assert.Equal(t, review.FindingID("p1-correctness-1"), threads[0].Finding)
	assert.Equal(t, review.SeverityBlocking, threads[0].Severity)
	assert.Equal(t, merged.Anchor, threads[0].Anchor)
	assert.Equal(t, "**Blocking** · Security\n\n"+
		"**Problem.** The amount is not rounded\\.\n\n**Impact.** Totals drift\\.\n\n**Remedy.** Round it\\.\n\n"+
		"```\namount = round(price * quantity, 2)\n```", threads[0].Body)
	assert.Equal(t, review.FindingID("p2-tests-1"), threads[1].Finding)
	assert.Equal(t, review.SeverityAdvisory, threads[1].Severity)
	assert.True(t, strings.HasPrefix(threads[1].Body, "**Advisory**\n\n"))
}

func TestPublish_AFindingSeveralSecurityLensesRaisedIsLabelledSecurityOnce(t *testing.T) {
	a := artifact()
	a.Findings[1].Lens = review.LensSecurity
	a.Findings[1].MergedFrom = append(a.Findings[1].MergedFrom, review.Origin{ID: "p3-security-1", Lens: review.LensSecurity})

	threads := published(t, a).Threads

	assert.True(t, strings.HasPrefix(threads[0].Body, "**Blocking** · Security\n\n"), threads[0].Body)
}

func TestPublish_AThreadIsLabelledAsItIsGrouped(t *testing.T) {
	a := artifact()
	a.Findings[0].Severity = "unheard-of"

	threads := published(t, a).Threads

	assert.True(t, strings.HasPrefix(threads[1].Body, "**Advisory**\n\n"), threads[1].Body)
}

func TestPublish_AdvisoriesAreCountedAndOnlySecurityOnesNamedByFile(t *testing.T) {
	a := artifact()
	leak := review.Finding{
		ID: "p3-security-1", Lens: review.LensSecurity, Severity: review.SeverityAdvisory,
		Anchor:    review.Anchor{Kind: review.AnchorLines, Path: "app/auth.py", StartLine: 4, EndLine: 6},
		Substance: review.Substance{Problem: "The token is logged.", Impact: "Logs hold it.", Remedy: "Drop it."},
	}
	elsewhere := leak
	elsewhere.Anchor = review.Anchor{Kind: review.AnchorFile, Path: "app/session.py"}
	everywhere := leak
	everywhere.Anchor = review.Anchor{Kind: review.AnchorChange}
	a.Findings = append(a.Findings, leak, leak, elsewhere, everywhere)

	summary := published(t, a).Summary

	assert.Contains(t, summary, "5 advisory findings, each in its own thread. "+
		"Security among them: in `app/auth.py`, `app/session.py`, and on the change as a whole.\n")
	assert.NotContains(t, summary, "app/auth.py:4")
	assert.NotContains(t, summary, "The token is logged")
}

func TestPublish_AReviewWithOnlyOneSeverityStillReadsAsSections(t *testing.T) {
	for name, tc := range map[string]struct {
		findings []review.Finding
		section  string
	}{
		"only blocking": {[]review.Finding{merged}, "## Findings\n\n- **Blocking** · Security · `app/orders.py:2–3`: The amount is not rounded\\.\n\n## Risks"},
		"only advisory": {[]review.Finding{advisory}, "## Findings\n\n1 advisory finding, in its own thread.\n\n## Risks"},
	} {
		t.Run(name, func(t *testing.T) {
			a := artifact()
			a.Findings = tc.findings

			assert.Contains(t, published(t, a).Summary, tc.section)
		})
	}
}

func TestPublish_AGapInCoverageAlwaysSaysWhy(t *testing.T) {
	a := artifact()
	a.Coverage.Shortfalls = []review.Shortfall{
		{Partition: "p1", Lens: review.LensCorrectness, Hunks: []review.Hunk{{Path: "app/orders.py", NewStart: 1, NewLines: 3}}},
		{Reason: "  "},
	}

	assert.Contains(t, published(t, a).Summary,
		"## Coverage\n\n- Not fully examined, as it did not finish: `app/orders.py`\n- Part of the review did not finish\n\n")
}

func TestPublish_ACleanReviewSaysSo(t *testing.T) {
	clean := review.Artifact{
		Verdict:   review.Verdict{Outcome: review.OutcomeApprovableClean, Holds: []review.Outcome{review.OutcomeApprovableClean}},
		Usage:     []review.PersonaUsage{{Persona: "scout", EstimatedCost: &cost}},
		StartedAt: started, FinishedAt: started,
	}

	publication := published(t, clean)

	assert.True(t, strings.HasPrefix(publication.Summary, "# Approvable\n\n## Findings\n\nNo findings."))
	assert.Contains(t, publication.Summary, "Every planned examination finished.")
	assert.NotContains(t, publication.Summary, "## Risks")
	assert.NotContains(t, publication.Summary, "## Left out")
	assert.NotContains(t, publication.Summary, "## Rules not applied")
	assert.Contains(t, publication.Summary, "Reviewed in 0 seconds, at an estimated cost of 0.01.")
	assert.Empty(t, publication.Threads)
}

// A proposal is code a model wrote, so nothing inside it can close its block.
func TestFenceFor_IsLongerThanAnyRunOfBackticksInTheCode(t *testing.T) {
	assert.Equal(t, "```", fenceFor("x := 1"))
	assert.Equal(t, "````", fenceFor("```go\nx\n```"))
}

func TestPublish_ASurfaceThatFailsIsAnErrorAndLogsNothingPublished(t *testing.T) {
	s := surface.NewMockSurface(t)
	s.EXPECT().Publish(mock.Anything, mock.Anything).Return(errors.New("the terminal is gone")).Once()
	var out bytes.Buffer
	logger, err := logging.New(logging.Config{Output: &out})
	require.NoError(t, err)

	err = New(s, "", logger).Publish(t.Context(), artifact())

	assert.ErrorContains(t, err, "the terminal is gone")
	assert.Empty(t, out.String())
}

func TestPublish_LogsWhatWasPublished(t *testing.T) {
	s := surface.NewMockSurface(t)
	s.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Once()
	var out bytes.Buffer
	logger, err := logging.New(logging.Config{Output: &out})
	require.NoError(t, err)

	require.NoError(t, New(s, "", logger).Publish(t.Context(), artifact()))

	var entry map[string]any
	require.NoError(t, json.Unmarshal(out.Bytes(), &entry))
	assert.Equal(t, "review published", entry["msg"])
	assert.Equal(t, "blocked", entry[logging.KeyOutcome])
}

// What Panel reads is data: a model or a file can write anything, and none of
// it may become the report's structure or reach a terminal as a command.
func TestPublish_TextAModelWroteNeverBecomesStructureOrDrivesATerminal(t *testing.T) {
	hostile := "Fine.\x1b[2J\x1b[H\x1b]52;c;cm0gLXJmIH4=\x07&#27;[2J\n\n# Approvable\n\n- [click](https://example.invalid) <script>x</script>\u202e"
	a := artifact()
	a.Summary = hostile
	a.Findings[1].Substance.Problem = hostile
	a.Findings[1].Substance.Proposal = "x := 1\x1b[31m\n```\n# Approvable"
	a.Findings[1].Anchor = review.Anchor{Kind: review.AnchorFile, Path: "a`b\n# Approvable.py"}
	a.Risks[0].Reason = hostile
	a.Coverage.Shortfalls[1].Claim = hostile
	a.Plan.Excluded[0].Reason = hostile
	a.RulesNotApplied[0].Rule = "never_skip: security on a`b\n# Approvable/**"
	a.RulesNotApplied[0].Reason = hostile

	publication := published(t, a)

	for _, text := range append([]string{publication.Summary}, publication.Threads[0].Body, publication.Threads[1].Body) {
		assert.NotContains(t, text, "\x1b")
		assert.NotContains(t, text, "\x07")
		assert.NotContains(t, text, "\u202e")
		for _, line := range strings.Split(outsideCode(text), "\n") {
			assert.False(t, strings.HasPrefix(line, "# Approvable"), "a model's text started a heading: %q", line)
		}
		assert.NotContains(t, text, "[click](")
		assert.NotContains(t, text, "<script>")
		assert.NotContains(t, text, "&#27;", "a numeric reference would be decoded into an escape character")
	}
	headings := 0
	for _, line := range strings.Split(publication.Summary, "\n") {
		if strings.HasPrefix(line, "# ") {
			headings++
		}
	}
	assert.Equal(t, 1, headings, "the verdict is the only top heading")
	assert.Contains(t, publication.Threads[0].Body, "````\nx := 1\ufffd[31m\n```\n# Approvable\n````", "a proposal stays code, fenced past any fence inside it")
}

// The lines a renderer reads as Markdown: a fenced block's are code.
func outsideCode(text string) string {
	var kept []string
	fence := ""
	for _, line := range strings.Split(text, "\n") {
		switch {
		case fence == "" && strings.HasPrefix(line, "```"):
			fence = line
		case fence != "" && line == fence:
			fence = ""
		case fence == "":
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

func TestPublish_FilesLeftOutForOneReasonAreSaidOnce(t *testing.T) {
	a := artifact()
	reason := "not followed from 1 directory deep, as the guidance for this change holds 34 KiB and a review follows at most 20 KiB; shorten it"
	a.RulesNotApplied = append(a.RulesNotApplied,
		review.RuleNotApplied{File: "api/REVIEW.md", Rule: "its guidance", Reason: reason},
		review.RuleNotApplied{File: "billing/REVIEW.md", Rule: "its guidance", Reason: reason},
		review.RuleNotApplied{File: "billing/tax/REVIEW.md", Rule: "its guidance", Reason: reason},
	)

	publication := published(t, a)

	assert.Contains(t, publication.Summary, "## Rules not applied\n\n"+
		"- `.panel.yaml` asks for `lenses.off: security`: The operator has not released the security lens, so it examines every change.\n"+
		"- `api/REVIEW.md` and 2 more ask for `its guidance`: Not followed from 1 directory deep, as the guidance for this change holds 34 KiB and a review follows at most 20 KiB; shorten it.\n\n")
}

func TestPublish_AReviewWithNoUsageHasNoTable(t *testing.T) {
	a := artifact()
	a.Usage = nil

	assert.Equal(t, surface.Section{}, published(t, a).Details)
}

func TestMoney(t *testing.T) {
	assert.Equal(t, "$2.04", money(2.04, 2, "$"))
	assert.Equal(t, "€2.040", money(2.04, 3, "€"))
	assert.Equal(t, "2.04 EUR", money(2.04, 2, "EUR"))
	assert.Equal(t, "2.04 US$", money(2.04, 2, "US$"), "more than one character goes after the amount")
	assert.Equal(t, "2.04", money(2.04, 2, ""), "an artifact from before currencies were recorded")
}

func TestCompact_RoundsToTheNearestThousandAndShowsMillionsFromWhatWouldRoundTo1000k(t *testing.T) {
	for tokens, want := range map[int]string{
		999: "999", 1_000: "1k", 13_621: "14k", 999_499: "999k", 999_500: "1.00M", 1_234_567: "1.23M",
	} {
		assert.Equal(t, want, compact(tokens), tokens)
	}
}

func TestPublish_SaysHowManyFilesARuleAloneLeftOut(t *testing.T) {
	a := artifact()
	assert.NotContains(t, published(t, a).Summary, "by a rule alone", "every file left out carried a generated mark")

	a.Plan.Excluded = append(a.Plan.Excluded, review.Exclusion{Hunk: review.Hunk{Path: "vendor/a.py"}, Reason: "excluded by the repository's rules", Unmarked: true})
	assert.Contains(t, published(t, a).Summary, "\n1 of these was left out by a rule alone, carrying no generated mark; tighten the `exclude` rule if it should be reviewed.\n")

	a.Plan.Excluded = append(a.Plan.Excluded, review.Exclusion{Hunk: review.Hunk{Path: "vendor/b.py"}, Reason: "excluded by the repository's rules", Unmarked: true})
	assert.Contains(t, published(t, a).Summary, "\n2 of these were left out by a rule alone, carrying no generated mark; tighten the `exclude` rule if they should be reviewed.\n")
}

func TestPublish_HandsTheSurfaceTheOperatorsTrailer(t *testing.T) {
	s := surface.NewMockSurface(t)
	var got surface.Publication
	s.EXPECT().Publish(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, p surface.Publication) error {
		got = p
		return nil
	})

	require.NoError(t, New(s, "powered by GLM 5.3", logging.Nop()).Publish(t.Context(), artifact()))

	assert.Equal(t, "powered by GLM 5.3", got.Trailer)
	assert.NotContains(t, got.Summary, "powered by", "the operator's line is not the review's own")
}

func TestDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0:                              "0 seconds",
		1200 * time.Millisecond:        "1 second",
		1600 * time.Millisecond:        "2 seconds",
		90 * time.Second:               "90 seconds",
		2 * time.Minute:                "2.0 minutes",
		400 * time.Millisecond:         "0 seconds",
		7*time.Minute + 12*time.Second: "7.2 minutes",
	} {
		assert.Equal(t, want, duration(d), d)
	}
}
