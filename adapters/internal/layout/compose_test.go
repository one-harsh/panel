package layout

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

var (
	started = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	cost    = 0.0123
)

func advisory() surfacev1.Finding {
	return surfacev1.Finding{
		ID: "p2-tests-1", Lens: "tests", Severity: surfacev1.FindingSeverityAdvisory, Anchor: wholeChange,
		Substance: surfacev1.Substance{Problem: "Nothing tests Y.", Impact: "Y can break unseen.", Remedy: "Test Y."},
	}
}

func merged() surfacev1.Finding {
	return surfacev1.Finding{
		ID: "p1-correctness-1", Lens: "correctness", Severity: surfacev1.FindingSeverityBlocking,
		Anchor: lines("app/orders.py", 2, 3),
		Substance: surfacev1.Substance{Problem: "The amount is not rounded.", Impact: "Totals drift.", Remedy: "Round it.",
			Proposal: ptr("amount = round(price * quantity, 2)\n")},
		MergedFrom: []surfacev1.Origin{
			{ID: "p1-correctness-1", Lens: "correctness", Severity: surfacev1.OriginSeverityAdvisory, Anchor: lines("app/orders.py", 2, 3)},
			{ID: "p1-security-1", Lens: "security", Severity: surfacev1.OriginSeverityBlocking, Anchor: lines("app/orders.py", 1, 3),
				Substance: surfacev1.Substance{Problem: "A buyer can be credited.", Impact: "Money moves the wrong way."}},
		},
	}
}

func publication() surfacev1.Publication {
	return surfacev1.Publication{
		Excluded: []surfacev1.Exclusion{
			{Hunk: surfacev1.Hunk{Path: "gen/x_pb2.py", NewStart: 1, NewLines: 2}, Reason: "generated: protoc"},
			{Hunk: surfacev1.Hunk{Path: "gen/x_pb2.py", NewStart: 9, NewLines: 1}, Reason: "generated: protoc"},
		},
		Findings: []surfacev1.Finding{advisory(), merged()},
		Risks: []surfacev1.Risk{
			{Source: surfacev1.RiskSourceScout, Reason: "Drops the orders table."},
			{Source: surfacev1.RiskSourceRules, Reason: "gen/x_pb2.py was left out on the Scout's judgement"},
		},
		Shortfalls: []surfacev1.Shortfall{
			{Partition: "p2", Lens: ptr("security"), Reason: "its budget ran out", Hunks: []surfacev1.Hunk{
				{Path: "app/orders.py", NewStart: 1, NewLines: 3}, {Path: "app/orders.py", NewStart: 9, NewLines: 2}, {Path: "app/discount.py", NewStart: 1, NewLines: 4},
			}},
			{Partition: "p2", Lens: ptr("tests"), Reason: "its budget ran out", Hunks: []surfacev1.Hunk{{Path: "tests/test_orders.py", NewStart: 1, NewLines: 5}}},
			{Partition: "p2", Lens: ptr("tests"), Reason: "a claim cited code its lens had not read", Claim: ptr("Y is unused.")},
			{Reason: "the Synthesizer did not finish"},
		},
		RulesNotApplied: []surfacev1.RuleNotApplied{{
			File: ".panel.yaml", Rule: "lenses.off: security", Reason: "the operator has not released the security lens, so it examines every change",
		}},
		Verdict: surfacev1.Verdict{Outcome: surfacev1.OutcomeBlocked, Holds: []surfacev1.Outcome{surfacev1.OutcomeBlocked, surfacev1.OutcomeNeedsAPerson, surfacev1.OutcomeIncomplete}},
		Summary: "One unrounded amount matters most.",
		Usage: []surfacev1.PersonaUsage{
			{Persona: "scout", InputTokens: 10, CacheWriteTokens: 20, CachedTokens: 30, OutputTokens: 40, EstimatedCost: &cost, DurationMS: 1500},
			{Persona: "specialist", Lens: ptr("security"), Partition: ptr("p2"), InputTokens: 1, DurationMS: 500},
		},
		StartedAt:  ptr(started),
		FinishedAt: ptr(started.Add(28 * time.Second)),
	}
}

func TestCompose_TheSummarySaysTheVerdictThenWhatBlocksAndNamesEverythingElse(t *testing.T) {
	summary := compose(publication(), CommonMark).summary

	at := -1
	for _, part := range []string{
		"# Blocked\n\nAlso needs a person, incomplete.",
		"One unrounded amount matters most\\.",
		"## Findings\n\n- **Blocking** · Security · `app/orders.py:2–3`: The amount is not rounded\\.\n\n" +
			"1 advisory, set out below.\n\n",
		"## Risks\n\n- Drops the orders table\\. *— raised by the Scout*\n- gen/x\\_pb2\\.py was left out on the Scout's judgement *— left to a person by the rules*",
		"## Coverage\n\n- Not fully examined for security, as its budget ran out: `app/orders.py`, `app/discount.py`\n- Not fully examined for tests, as its budget ran out: `tests/test_orders.py`\n" +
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

func TestCompose_SaysHowLongTheReviewTookOnlyFromBothTimes(t *testing.T) {
	for name, tc := range map[string]struct {
		started, finished *time.Time
		want              string
	}{
		"both":                      {ptr(started), ptr(started.Add(28 * time.Second)), "Reviewed in 28 seconds, reading"},
		"neither":                   {nil, nil, "Reviewed, reading"},
		"no start":                  {nil, ptr(started), "Reviewed, reading"},
		"no finish":                 {ptr(started), nil, "Reviewed, reading"},
		"a finish before its start": {ptr(started), ptr(started.Add(-time.Second)), "Reviewed, reading"},
	} {
		t.Run(name, func(t *testing.T) {
			p := publication()
			p.StartedAt, p.FinishedAt = tc.started, tc.finished

			assert.Contains(t, compose(p, CommonMark).summary, tc.want)
		})
	}
}

func TestCompose_SaysWhatTheReviewCostWhenEveryPersonaIsPriced(t *testing.T) {
	p := publication()
	p.Usage = p.Usage[:1]
	p.Currency = ptr("$")
	p.FinishedAt = ptr(started.Add(7*time.Minute + 12*time.Second))

	assert.True(t, strings.HasSuffix(compose(p, CommonMark).summary, "Reviewed in 7.2 minutes, reading 60 tokens (50% from the cache) and writing 40, at an estimated cost of $0.01."))
}

func TestCompose_SaysThatNoModelWasRun(t *testing.T) {
	p := publication()
	p.Usage = nil

	assert.True(t, strings.HasSuffix(compose(p, CommonMark).summary, "Reviewed in 28 seconds, with no model run."))
}

func TestCompose_GivesEachPersonasUsageForAReaderWhoWantsIt(t *testing.T) {
	details := compose(publication(), CommonMark).details

	assert.Equal(t, "Usage per persona", details.title)
	assert.Equal(t, "| Persona | Fresh | Stored | Reused | Output | Cost | Total run time |\n|---|---:|---:|---:|---:|---:|---:|\n"+
		"| Scout | 10 | 20 | 30 | 40 | 0.012 | 2 seconds |\n"+
		"| security | 1 | 0 | 0 | 0 | not known | 0 seconds |\n\nRuns overlap, so their total can be longer than the review took.", details.body)
}

func TestCompose_SumsEachLensAcrossItsPartitions(t *testing.T) {
	p := publication()
	half := 0.5
	p.Usage = []surfacev1.PersonaUsage{
		{Persona: "specialist", Lens: ptr("correctness"), Partition: ptr("p1"), InputTokens: 1_000, OutputTokens: 10, EstimatedCost: &half, DurationMS: 60_000},
		{Persona: "specialist", Lens: ptr("tests"), Partition: ptr("p1"), InputTokens: 5, EstimatedCost: &half},
		{Persona: "specialist", Lens: ptr("correctness"), Partition: ptr("p2"), InputTokens: 234, OutputTokens: 5, EstimatedCost: &half, DurationMS: 30_000},
	}
	p.Currency = ptr("$")

	assert.Equal(t, "| Persona | Fresh | Stored | Reused | Output | Cost | Total run time |\n|---|---:|---:|---:|---:|---:|---:|\n"+
		"| correctness | 1,234 | 0 | 0 | 15 | $1.000 | 90 seconds |\n"+
		"| tests | 5 | 0 | 0 | 0 | $0.500 | 0 seconds |\n\nRuns overlap, so their total can be longer than the review took.", compose(p, CommonMark).details.body)
}

func TestGrouped(t *testing.T) {
	assert.Equal(t, "1,234,567", grouped(1_234_567))
	assert.Equal(t, "999", grouped(999))
}

func TestCompose_EachFindingHasItsThreadBlockingFirstNamingOnlySecurity(t *testing.T) {
	threads := compose(publication(), CommonMark).threads

	require.Len(t, threads, 2)
	assert.Equal(t, surfacev1.FindingSeverityBlocking, threads[0].severity)
	assert.Equal(t, merged().Anchor, threads[0].anchor)
	assert.Equal(t, "**Blocking** · Security\n\n"+
		"**Problem.** The amount is not rounded\\.\n\n**Impact.** Totals drift\\.\n\n**Remedy.** Round it\\.\n\n"+
		"**Proposal.** amount = round\\(price \\* quantity, 2\\)", threads[0].body)
	assert.Equal(t, surfacev1.FindingSeverityAdvisory, threads[1].severity)
	assert.True(t, strings.HasPrefix(threads[1].body, "**Advisory**\n\n"))
}

func TestCompose_AFindingSeveralSecurityLensesRaisedIsLabelledSecurityOnce(t *testing.T) {
	p := publication()
	p.Findings[1].Lens = "security"
	p.Findings[1].MergedFrom = append(p.Findings[1].MergedFrom, surfacev1.Origin{ID: "p3-security-1", Lens: "security", Anchor: lines("app/orders.py", 2, 3)})

	threads := compose(p, CommonMark).threads

	assert.True(t, strings.HasPrefix(threads[0].body, "**Blocking** · Security\n\n"), threads[0].body)
}

func TestCompose_AThreadIsLabelledAsItIsGrouped(t *testing.T) {
	p := publication()
	p.Findings[0].Severity = "unheard-of"

	threads := compose(p, CommonMark).threads

	assert.True(t, strings.HasPrefix(threads[1].body, "**Advisory**\n\n"), threads[1].body)
}

func TestCompose_AdvisoriesAreCountedAndOnlySecurityOnesNamedByFile(t *testing.T) {
	p := publication()
	leak := surfacev1.Finding{
		ID: "p3-security-1", Lens: "security", Severity: surfacev1.FindingSeverityAdvisory, Anchor: lines("app/auth.py", 4, 6),
		Substance: surfacev1.Substance{Problem: "The token is logged.", Impact: "Logs hold it.", Remedy: "Drop it."},
	}
	elsewhere := leak
	elsewhere.Anchor = file("app/session.py")
	everywhere := leak
	everywhere.Anchor = wholeChange
	p.Findings = append(p.Findings, leak, leak, elsewhere, everywhere)

	summary := compose(p, CommonMark).summary

	assert.Contains(t, summary, "5 advisories, each set out below. "+
		"Security among them: in `app/auth.py`, `app/session.py`, and on the change as a whole.\n")
	assert.NotContains(t, summary, "app/auth.py:4")
	assert.NotContains(t, summary, "The token is logged")
}

func TestCompose_AdvisoriesOfEarlierReviewsAreCountedApartFromTheNewOnes(t *testing.T) {
	counted := func(ids ...string) string {
		p := publication()
		p.Findings = nil
		for _, id := range ids {
			finding := advisory()
			finding.ID = id
			switch id {
			case "raised here":
				finding.RaisedAt = ptr(surfacev1.Revision(closedAt))
			case "raised before":
				finding.RaisedAt = ptr(surfacev1.Revision("41ab"))
			}
			p.Findings = append(p.Findings, finding)
		}
		host := Host{Reviewed: closedAt, Threaded: map[string]bool{"threaded": true}, Threads: map[string]string{"threaded": "https://host/thread"}}
		_, said, _ := strings.Cut(compose(p, CommonMark.On(host)).summary, "## Findings\n\n")
		said, _, _ = strings.Cut(said, "\n\n## ")
		return said
	}
	const none = "No blocking findings.\n\n"

	assert.Equal(t, none+"2 advisories, each set out below.", counted("raised here", "not recorded"))
	assert.Equal(t, none+"1 new advisory and 2 from earlier reviews, each in its own thread or set out below.", counted("raised here", "raised before", "threaded"))
	assert.Equal(t, none+"2 new advisories and 1 from an earlier review, each set out below.", counted("raised here", "raised here", "raised before"))
	assert.Equal(t, none+"2 advisories from earlier reviews, each in its own thread or set out below.", counted("raised before", "threaded"))
	assert.Equal(t, none+"1 advisory from an earlier review, in its own thread.", counted("threaded"))
}

func TestCompose_ABlockingFindingFromAnEarlierReviewIsStillOpen(t *testing.T) {
	p := publication()
	p.Findings = []surfacev1.Finding{merged()}
	p.Findings[0].RaisedAt = ptr(surfacev1.Revision("41ab"))
	const said = "- **Blocking** · Security%s · `app/orders.py:2–3`: The amount is not rounded\\.\n\n"

	p.Findings[0].PlacedAt = ptr(surfacev1.Revision(closedAt))
	assert.Contains(t, compose(p, CommonMark.On(Host{Reviewed: closedAt})).summary, fmt.Sprintf(said, " · still open"))
	p.Findings[0].PlacedAt = nil
	assert.Contains(t, compose(p, CommonMark.On(Host{Reviewed: "41ab"})).summary, fmt.Sprintf(said, ""))
}

func TestThreadOf_AMergedFindingNamesTheOtherPlacesItWasRaisedOn(t *testing.T) {
	raisedOn := func(anchors ...surfacev1.Anchor) surfacev1.Finding {
		f := merged()
		f.MergedFrom = nil
		for _, anchor := range append([]surfacev1.Anchor{f.Anchor}, anchors...) {
			f.MergedFrom = append(f.MergedFrom, surfacev1.Origin{Lens: "correctness", Anchor: anchor})
		}
		return f
	}
	linking := CommonMark.On(Host{LinkTo: func(anchor surfacev1.Anchor, _ surfacev1.Revision) string {
		if anchor.Kind != surfacev1.AnchorKindLines {
			return ""
		}
		return "https://host/" + *anchor.Path
	}})
	for name, tc := range map[string]struct {
		finding surfacev1.Finding
		profile Profile
		want    string
	}{
		"another file":  {raisedOn(lines("app/invoice.py", 7, 7)), linking, "**Also raised on** [`app/invoice.py:7`](https://host/app/invoice.py)."},
		"with no links": {raisedOn(lines("app/invoice.py", 7, 7)), CommonMark, "**Also raised on** `app/invoice.py:7`."},
		"several places": {raisedOn(lines("app/invoice.py", 7, 9), file("README.md"), wholeChange), linking,
			"**Also raised on** [`app/invoice.py:7–9`](https://host/app/invoice.py), `README.md` and `the change as a whole`."},
		"other lines of its file": {raisedOn(lines("app/orders.py", 40, 41)), CommonMark, "**Also raised on** `app/orders.py:40–41`."},
		"one place twice":         {raisedOn(lines("app/invoice.py", 7, 9), lines("app/invoice.py", 9, 12)), CommonMark, "**Also raised on** `app/invoice.py:7–9`."},
	} {
		t.Run(name, func(t *testing.T) {
			assert.True(t, strings.HasSuffix(threadOf(tc.finding, tc.profile), "\n\n"+tc.want), threadOf(tc.finding, tc.profile))
		})
	}
	for name, finding := range map[string]surfacev1.Finding{
		"not merged":               advisory(),
		"merged over the lines":    raisedOn(lines("app/orders.py", 3, 9)),
		"merged on the file":       raisedOn(file("app/orders.py")),
		"merged at the same place": raisedOn(lines("app/orders.py", 2, 3)),
	} {
		t.Run(name, func(t *testing.T) {
			assert.NotContains(t, threadOf(finding, linking), "Also raised on")
		})
	}
}

func TestCompose_AFindingStillOpenNamesThePlacesItsThreadMayNot(t *testing.T) {
	p := publication()
	p.Findings[1].MergedFrom = append(p.Findings[1].MergedFrom, surfacev1.Origin{ID: "p2-tests-9", Lens: "tests", Anchor: lines("app/invoice.py", 7, 7)})
	id := p.Findings[1].ID
	threaded := map[string]bool{id: true}

	assert.Contains(t, compose(p, CommonMark.On(Host{Threaded: threaded, Threads: map[string]string{id: "https://host/thread"}})).summary,
		"still open · [`app/orders.py:2–3`](https://host/thread): The amount is not rounded\\. **Also raised on** `app/invoice.py:7`.\n")
	assert.NotContains(t, compose(p, CommonMark.On(Host{Threaded: threaded})).summary, "Also raised on", "a thread this review opens names them")
}

func TestCompose_AReviewWithOnlyOneSeverityStillReadsAsSections(t *testing.T) {
	for name, tc := range map[string]struct {
		findings []surfacev1.Finding
		section  string
	}{
		"only blocking": {[]surfacev1.Finding{merged()}, "## Findings\n\n- **Blocking** · Security · `app/orders.py:2–3`: The amount is not rounded\\.\n\n## Risks"},
		"only advisory": {[]surfacev1.Finding{advisory()}, "## Findings\n\nNo blocking findings.\n\n1 advisory, set out below.\n\n## Risks"},
	} {
		t.Run(name, func(t *testing.T) {
			p := publication()
			p.Findings = tc.findings

			assert.Contains(t, compose(p, CommonMark).summary, tc.section)
		})
	}
}

func TestCompose_AGapInCoverageAlwaysSaysWhy(t *testing.T) {
	p := publication()
	p.Shortfalls = []surfacev1.Shortfall{
		{Partition: "p1", Lens: ptr("correctness"), Hunks: []surfacev1.Hunk{{Path: "app/orders.py", NewStart: 1, NewLines: 3}}},
		{Reason: "  "},
	}

	assert.Contains(t, compose(p, CommonMark).summary,
		"## Coverage\n\n- Not fully examined for correctness, as it did not finish: `app/orders.py`\n- Part of the review did not finish\n\n")
}

func TestCompose_AGapInCoverageNamesTheLensesThatLeftIt(t *testing.T) {
	short := func(lens *string, reason, path string) surfacev1.Shortfall {
		return surfacev1.Shortfall{Partition: "p1", Lens: lens, Reason: reason, Hunks: []surfacev1.Hunk{{Path: path, NewStart: 1, NewLines: 3}}}
	}
	const time, budget = "the review ran out of time", "its budget ran out"
	for name, tc := range map[string]struct {
		shortfalls []surfacev1.Shortfall
		want       string
	}{
		"several over the same files": {[]surfacev1.Shortfall{short(ptr("security"), time, "a.py"), short(ptr("intent_and_scope"), time, "a.py"), short(ptr("tests"), time, "a.py")},
			"- Not fully examined for security, intent and scope and tests, as the review ran out of time: `a.py`\n"},
		"over different files": {[]surfacev1.Shortfall{short(ptr("security"), time, "a.py"), short(ptr("tests"), time, "b.py")},
			"- Not fully examined for security, as the review ran out of time: `a.py`\n- Not fully examined for tests, as the review ran out of time: `b.py`\n"},
		"for different reasons": {[]surfacev1.Shortfall{short(ptr("security"), time, "a.py"), short(ptr("tests"), budget, "a.py")},
			"- Not fully examined for security, as the review ran out of time: `a.py`\n- Not fully examined for tests, as its budget ran out: `a.py`\n"},
		"one lens in two partitions": {[]surfacev1.Shortfall{short(ptr("tests"), budget, "a.py"), short(ptr("tests"), budget, "b.py")},
			"- Not fully examined for tests, as its budget ran out: `a.py`, `b.py`\n"},
		"no lens's": {[]surfacev1.Shortfall{short(nil, "the Scout did not plan the review", "a.py")},
			"- Not fully examined, as the Scout did not plan the review: `a.py`\n"},
	} {
		t.Run(name, func(t *testing.T) {
			p := publication()
			p.Shortfalls = tc.shortfalls

			assert.Contains(t, compose(p, CommonMark).summary, "## Coverage\n\n"+tc.want+"\n")
		})
	}
}

func TestCompose_ACleanReviewSaysSo(t *testing.T) {
	clean := surfacev1.Publication{
		Verdict:   surfacev1.Verdict{Outcome: surfacev1.OutcomeApprovableClean, Holds: []surfacev1.Outcome{surfacev1.OutcomeApprovableClean}},
		Usage:     []surfacev1.PersonaUsage{{Persona: "scout", EstimatedCost: &cost}},
		StartedAt: ptr(started), FinishedAt: ptr(started),
	}

	report := compose(clean, CommonMark)

	assert.True(t, strings.HasPrefix(report.summary, "# Approvable\n\n## Findings\n\nNo findings."))
	assert.Contains(t, report.summary, "Every planned examination finished.")
	assert.NotContains(t, report.summary, "## Risks")
	assert.NotContains(t, report.summary, "## Left out")
	assert.NotContains(t, report.summary, "## Rules not applied")
	assert.Contains(t, report.summary, "Reviewed in 0 seconds, at an estimated cost of 0.01.")
	assert.Empty(t, report.threads)
}

// A proposal is code a model wrote, so nothing inside it can close its block.
func TestFenceFor_IsLongerThanAnyRunOfBackticksInTheCode(t *testing.T) {
	assert.Equal(t, "```", fenceFor("x := 1"))
	assert.Equal(t, "````", fenceFor("```go\nx\n```"))
}

func TestCompose_LensesThatReadTheSameOnceEscapedStayTwoRows(t *testing.T) {
	p := publication()
	p.Usage = []surfacev1.PersonaUsage{
		{Persona: "specialist", Lens: ptr("a" + bell), InputTokens: 1},
		{Persona: "specialist", Lens: ptr("a" + escape), InputTokens: 2},
	}

	body := usagePerPersona(p.Usage, "", CommonMark).body

	assert.Equal(t, 2, strings.Count(body, "| a"+replaced+" |"), body)
}

// What Panel reads is data: a model or a file can write anything, and none of
// it may become the report's structure or reach a terminal as a command.
func TestCompose_TextAModelWroteNeverBecomesStructureOrDrivesATerminal(t *testing.T) {
	hostile := "Fine." + clearScreen + cursorHome + clipboardAttack + "&#27;[2J\n\n# Approvable\n\n- [click](https://example.invalid) <script>x</script>" + rightToLeftOverride
	p := publication()
	p.Summary = hostile
	p.Findings[1].Substance.Problem = hostile
	p.Findings[1].Substance.Proposal = ptr("x := 1" + red + "\n```\n# Approvable")
	p.Findings[1].Anchor = file("a`b\n# Approvable.py")
	p.Risks[0].Reason = hostile
	p.Risks = append(p.Risks, surfacev1.Risk{Source: surfacev1.RiskSourceRules, Reason: hostile, Blocks: ptr(true)})
	p.Shortfalls[1].Claim = ptr(hostile)
	p.Excluded[0].Reason = hostile
	p.RulesNotApplied[0].Rule = "never_skip: security on a`b\n# Approvable/**"
	p.RulesNotApplied[0].Reason = hostile
	p.Usage[0].Lens = ptr(hostile)
	p.Currency = ptr(hostile)
	p.Closed = []surfacev1.ClosedFinding{{ID: "f0", Anchor: file("a`b\n# Approvable.py"), Problem: hostile, Cause: surfacev1.ClosedFindingCauseAccepted, By: ptr(hostile)}}

	report := compose(p, CommonMark)

	for _, text := range append([]string{report.summary, report.closed.body, report.details.body}, report.threads[0].body, report.threads[1].body) {
		assert.NotContains(t, text, escape)
		assert.NotContains(t, text, bell)
		assert.NotContains(t, text, rightToLeftOverride)
		for _, line := range strings.Split(outsideCode(text), "\n") {
			assert.False(t, strings.HasPrefix(line, "# Approvable"), "a model's text started a heading: %q", line)
		}
		assert.NotContains(t, text, "[click](")
		assert.NotContains(t, text, "<script>")
		assert.NotContains(t, text, "&#27;", "a numeric reference would be decoded into an escape character")
	}
	headings := 0
	for _, line := range strings.Split(report.summary, "\n") {
		if strings.HasPrefix(line, "# ") {
			headings++
		}
	}
	assert.Equal(t, 1, headings, "the verdict is the only top heading")
	assert.Contains(t, report.threads[0].body, "````\nx := 1"+replaced+"[31m\n```\n# Approvable\n````", "a proposal stays code, fenced past any fence inside it")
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

func TestCompose_ALensThatMarksCodeStaysInItsCell(t *testing.T) {
	body := usagePerPersona([]surfacev1.PersonaUsage{{Persona: "specialist", Lens: ptr("`a|b`")}}, "", CommonMark).body

	assert.Contains(t, body, "| \\`a\\|b\\` |")
}

func TestCompose_FilesLeftOutForOneReasonAreSaidOnce(t *testing.T) {
	p := publication()
	reason := "not followed from 1 directory deep, as the guidance for this change holds 34 KiB and a review follows at most 20 KiB; shorten it"
	p.RulesNotApplied = append(p.RulesNotApplied,
		surfacev1.RuleNotApplied{File: "api/REVIEW.md", Rule: "its guidance", Reason: reason},
		surfacev1.RuleNotApplied{File: "billing/REVIEW.md", Rule: "its guidance", Reason: reason},
		surfacev1.RuleNotApplied{File: "billing/tax/REVIEW.md", Rule: "its guidance", Reason: reason},
	)

	assert.Contains(t, compose(p, CommonMark).summary, "## Rules not applied\n\n"+
		"- `.panel.yaml` asks for `lenses.off: security`: The operator has not released the security lens, so it examines every change.\n"+
		"- `api/REVIEW.md` and 2 more ask for `its guidance`: Not followed from 1 directory deep, as the guidance for this change holds 34 KiB and a review follows at most 20 KiB; shorten it.\n\n")
}

const closedAt = "7e1d0000000000000000000000000000000000cc"

func closedFindingsOfAReReview() []surfacev1.ClosedFinding {
	at := ptr(surfacev1.Revision(closedAt))
	return []surfacev1.ClosedFinding{
		{ID: "41ab000-p1-tests-1", Anchor: file("tests/test_orders.py"), Problem: "Rounding is not tested.", Cause: surfacev1.ClosedFindingCauseFixed, At: at},
		{ID: "41ab000-p1-tests-2", Anchor: wholeChange, Problem: "Nothing tests Y.", Cause: surfacev1.ClosedFindingCauseWithdrawn, At: at},
		{ID: "41ab000-p1-correctness-1", Anchor: lines("app/orders.py", 2, 3), Problem: "The amount is not rounded.",
			Cause: surfacev1.ClosedFindingCauseAccepted, By: ptr("the *author*"), At: at},
		{ID: "41ab000-p1-correctness-2", Anchor: lines("app/orders.py", 9, 9), Problem: "Z drifts.", Cause: surfacev1.ClosedFindingCauseResolvedByPerson},
		{ID: "41ab000-p1-correctness-3", Anchor: wholeChange, Problem: "W drifts.", Cause: surfacev1.ClosedFindingCauseResolvedByPerson, By: ptr("reviewer"), At: at},
		{ID: "41ab000-p1-correctness-4", Anchor: file("app/earlier.py"), Problem: "V drifts.", Cause: surfacev1.ClosedFindingCauseFixed, At: ptr(surfacev1.Revision("41ab"))},
	}
}

// One with no head recorded is listed too, since an earlier review may not have
// told it.
func TestCompose_ListsTheFindingsThisReviewClosedUnderTheirCount(t *testing.T) {
	p := publication()
	p.Closed = closedFindingsOfAReReview()
	reviewed := CommonMark.On(Host{Reviewed: closedAt})

	report := compose(p, reviewed)

	assert.Equal(t, section{title: "5 earlier findings closed", body: "- `tests/test_orders.py` · Fixed, at `7e1d000`: Rounding is not tested\\.\n" +
		"- `the change as a whole` · Withdrawn, at `7e1d000`: Nothing tests Y\\.\n" +
		"- `app/orders.py:2–3` · Accepted, at `7e1d000`, by the \\*author\\*: The amount is not rounded\\.\n" +
		"- `app/orders.py:9` · Resolved by a person: Z drifts\\.\n" +
		"- `the change as a whole` · Resolved, at `7e1d000`, by reviewer: W drifts\\."}, report.closed)
	assert.Len(t, report.threads, 2, "a closed finding has no thread")
	assert.NotContains(t, report.summary, "Closed at")
	assert.NotContains(t, report.summary+report.closed.body, "41ab000", "identifiers stay in the publication")
	stands := p
	stands.Risks = []surfacev1.Risk{{Source: surfacev1.RiskSourceRules, Reason: "accepted", Finding: ptr("41ab000-p1-correctness-4")}}
	assert.Contains(t, compose(stands, reviewed).closed.body, "- `app/earlier.py` · Fixed, at `41ab`: V drifts\\.", "a risk still names it")
	p.Closed = p.Closed[:1]
	assert.Equal(t, "1 earlier finding closed", compose(p, reviewed).closed.title)
}

func TestCompose_AClosedFindingWithAThreadIsCountedByCauseAndLinked(t *testing.T) {
	p := publication()
	p.Findings, p.Closed = nil, closedFindingsOfAReReview()
	p.Closed = append(p.Closed, surfacev1.ClosedFinding{ID: "hostile", Anchor: file("a`]\n# b.py"), Problem: "x", Cause: surfacev1.ClosedFindingCauseFixed, At: p.Closed[0].At})
	threads := map[string]string{}
	for i, finding := range p.Closed {
		threads[finding.ID] = fmt.Sprintf("https://host/%d", i)
	}
	profile := CommonMark.On(Host{Reviewed: closedAt, Threads: threads})

	report := compose(p, profile)

	assert.Contains(t, report.summary, "## Findings\n\nNo findings.\n\n"+
		"Closed at `7e1d000`: 2 fixed ([`tests/test_orders.py`](https://host/0), [``a`] # b.py``](https://host/6)), "+
		"1 withdrawn ([`the change as a whole`](https://host/1)), 1 accepted ([`app/orders.py:2–3`](https://host/2)), "+
		"1 resolved by a person ([`the change as a whole`](https://host/4)). More on their threads.\n\n")
	assert.Equal(t, section{title: "1 more earlier finding closed", body: "- `app/orders.py:9` · Resolved by a person: Z drifts\\."}, report.closed)
	p.Risks = []surfacev1.Risk{{Source: surfacev1.RiskSourceRules, Reason: "accepted", Finding: ptr("41ab000-p1-correctness-4")}}
	assert.Equal(t, report.closed, compose(p, profile).closed, "a risk links to the thread instead")
	p.Closed[1].At = nil
	assert.Equal(t, "2 more earlier findings closed", compose(p, profile).closed.title)
	p.Closed = p.Closed[:1]
	assert.Contains(t, compose(p, profile).summary, "Closed at `7e1d000`: 1 fixed ([`tests/test_orders.py`](https://host/0)). More on its thread.\n\n")
}

func TestCompose_AClosedFindingFoundAgainIsToldWhicheverReviewClosedIt(t *testing.T) {
	p := publication()
	p.Closed = []surfacev1.ClosedFinding{{ID: "c1", Anchor: lines("a.py", 4, 6), Problem: "Y drifts.", Cause: surfacev1.ClosedFindingCauseWithdrawn,
		At: ptr(surfacev1.Revision("41ab")), FoundAgain: ptr(surfacev1.Revision(closedAt))}}

	assert.Equal(t, "- `a.py:4–6` · Withdrawn, at `41ab`, found again with its code unchanged: Y drifts\\.", compose(p, CommonMark.On(Host{Reviewed: closedAt})).closed.body)
	assert.Empty(t, compose(p, CommonMark.On(Host{Reviewed: "9f2c"})).closed.body, "a later review does not tell it again")
	threaded := CommonMark.On(Host{Reviewed: closedAt, Threads: map[string]string{"c1": "https://host/1"}})
	assert.Contains(t, compose(p, threaded).summary, "\n\nFound again at `7e1d000` and left closed, since the code has not changed: "+
		"1 withdrawn ([`a.py:4–6`](https://host/1)). More on its thread.\n\n")
	assert.NotContains(t, compose(p, threaded).summary, "Closed at")
	p.Closed[0].At = ptr(surfacev1.Revision(closedAt))
	assert.NotContains(t, compose(p, threaded).summary, "Closed at", "closed and found again in one review, it is told once")
	assert.Contains(t, compose(p, threaded).summary, "Found again at `7e1d000` and left closed")
}

func TestCompose_ARiskAboutAFindingLinksToItsThreadWhereItHasOne(t *testing.T) {
	p := publication()
	p.Risks = []surfacev1.Risk{{Source: surfacev1.RiskSourceRules, Reason: "the blocking finding on a.py was accepted", Finding: ptr("f1")}}

	assert.Contains(t, compose(p, CommonMark.On(Host{Threads: map[string]string{"f1": "https://host/1"}})).summary,
		"- the blocking finding on a\\.py was accepted ([its thread](https://host/1)) *— left to a person by the rules*\n")
	assert.Contains(t, compose(p, CommonMark).summary, "- the blocking finding on a\\.py was accepted *— left to a person by the rules*\n")
	p.Risks = []surfacev1.Risk{{ID: ptr("r1"), Source: surfacev1.RiskSourceScout, Reason: "drops totals"}}
	assert.Contains(t, compose(p, CommonMark.On(Host{Threads: map[string]string{"r1": "https://host/2"}})).summary,
		"- drops totals ([its thread](https://host/2)) *— raised by the Scout*\n", "a risk with a thread of its own")
}

func TestCompose_ARiskIsSaidToHaveClosedOnlyByTheReviewThatClosedIt(t *testing.T) {
	p := publication()
	p.Risks = nil
	p.ClosedRisks = []surfacev1.ClosedRisk{
		{ID: "r1", Risk: "drops totals", Cause: surfacev1.ClosedRiskCauseNoLongerStands, At: "9f2c"},
		{ID: "r2", Risk: "opens refunds", Cause: surfacev1.ClosedRiskCauseNoLongerStands, At: "41ab"},
		{ID: "r3", Risk: "sends mail", Cause: "set_*aside*", At: "9f2c"},
	}

	assert.Contains(t, compose(p, CommonMark.On(Host{Reviewed: "9f2c", Threads: map[string]string{"r1": "https://host/1"}})).summary,
		"## Risks\n\n- No longer a risk: drops totals ([its thread](https://host/1)) *— it is no longer raised as a risk*\n"+
			"- No longer a risk: sends mail *— set\\_\\*aside\\**\n\n")
	assert.NotContains(t, compose(p, CommonMark.On(Host{Reviewed: "aaaa"})).summary, "## Risks")
}

func TestCompose_ARiskRaisedAgainSaysHowTheEarlierOneWasSettled(t *testing.T) {
	p := publication()
	risk := surfacev1.Risk{ID: ptr("r2"), RecursOf: ptr("r1"), Source: surfacev1.RiskSourceScout, Reason: "drops totals"}
	p.Risks = []surfacev1.Risk{risk}
	p.ClosedRisks = []surfacev1.ClosedRisk{{ID: "r1", Risk: "drops totals", Cause: surfacev1.ClosedRiskCauseResolvedByPerson, By: ptr("jo"), At: "41ab"}}
	profile := CommonMark.On(Host{Reviewed: "9f2c", Threads: map[string]string{"r1": "https://host/1"}})
	const earlier = "[an earlier risk](https://host/1) here was resolved by jo, and its code changed since"

	assert.Contains(t, compose(p, profile).summary, "## Risks\n\n- drops totals *— raised by the Scout again: "+earlier+"*\n\n")
	assert.Equal(t, "**Risk for a person to weigh**\n\ndrops totals\n\n*Raised again: "+earlier+"*", RiskThread(risk, p.ClosedRisks, profile))
	p.ClosedRisks[0].By = nil
	assert.Contains(t, compose(p, profile).summary, " here was resolved by a person, and")
	p.ClosedRisks[0].Cause, p.ClosedRisks[0].Reason = surfacev1.ClosedRiskCauseWithdrawn, ptr("The ledger keeps them.")
	assert.Contains(t, compose(p, profile).summary, " here was withdrawn by the Scout, and")
	assert.Equal(t, "**No longer a risk** at `41ab`: withdrawn by the Scout: The ledger keeps them.", ClosedRisk(p.ClosedRisks[0], profile))
}

// A cause this layout does not know is still said, as it came.
func TestCompose_AClosedFindingsUnknownCauseIsShownAsItCame(t *testing.T) {
	p := publication()
	p.Closed = []surfacev1.ClosedFinding{{ID: "f0", Anchor: wholeChange, Problem: "Y drifts.", Cause: "superseded_*now*"}}

	assert.Equal(t, "- `the change as a whole` · superseded\\_\\*now\\*: Y drifts\\.", compose(p, CommonMark).closed.body)
}

func TestCompose_AReviewWithNothingClosedHasNoClosedBlock(t *testing.T) {
	assert.Equal(t, section{}, compose(publication(), CommonMark).closed)
}

func TestCompose_AReviewWithNoUsageHasNoTable(t *testing.T) {
	p := publication()
	p.Usage = nil

	assert.Equal(t, section{}, compose(p, CommonMark).details)
}

func TestMoney(t *testing.T) {
	assert.Equal(t, "$2.04", money(2.04, 2, "$", CommonMark))
	assert.Equal(t, apart+"$2.04", money(2.04, 2, "$", GitHub), "the sign stays ahead of the amount where it is parted from what stands before it")
	assert.Equal(t, "€2.040", money(2.04, 3, "€", CommonMark))
	assert.Equal(t, "2.04 EUR", money(2.04, 2, "EUR", CommonMark))
	assert.Equal(t, "2.04 US$", money(2.04, 2, "US$", CommonMark), "more than one character goes after the amount")
	assert.Equal(t, "2.04", money(2.04, 2, "", CommonMark), "a review with no currency recorded")
}

func TestCompact_RoundsToTheNearestThousandAndShowsMillionsFromWhatWouldRoundTo1000k(t *testing.T) {
	for tokens, want := range map[int]string{
		999: "999", 1_000: "1k", 13_621: "14k", 999_499: "999k", 999_500: "1.00M", 1_234_567: "1.23M",
	} {
		assert.Equal(t, want, compact(tokens), tokens)
	}
}

func TestCompose_SaysHowManyFilesARuleAloneLeftOut(t *testing.T) {
	p := publication()
	assert.NotContains(t, compose(p, CommonMark).summary, "by a rule alone", "every file left out carried a generated mark")

	p.Excluded = append(p.Excluded, surfacev1.Exclusion{Hunk: surfacev1.Hunk{Path: "vendor/a.py"}, Reason: "excluded by the repository's rules", Unmarked: ptr(true)})
	assert.Contains(t, compose(p, CommonMark).summary, "\n1 of these was left out by a rule alone, carrying no generated mark; tighten the `exclude` rule if it should be reviewed.\n")

	p.Excluded = append(p.Excluded, surfacev1.Exclusion{Hunk: surfacev1.Hunk{Path: "vendor/b.py"}, Reason: "excluded by the repository's rules", Unmarked: ptr(true)})
	assert.Contains(t, compose(p, CommonMark).summary, "\n2 of these were left out by a rule alone, carrying no generated mark; tighten the `exclude` rule if they should be reviewed.\n")
}

func TestCompose_TheOperatorsTrailerIsNotTheReviewsOwn(t *testing.T) {
	p := publication()
	p.Trailer = ptr("powered by GLM 5.3")

	assert.NotContains(t, compose(p, CommonMark).summary, "powered by")
	assert.True(t, strings.HasSuffix(Markdown(p, CommonMark, true), "<sub>powered by GLM 5.3</sub>\n"))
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

func TestCompose_WhatTheRulesBlockOnIsSaidWithTheVerdictNotAmongTheRisks(t *testing.T) {
	p := surfacev1.Publication{
		Verdict: surfacev1.Verdict{Outcome: surfacev1.OutcomeBlocked, Holds: []surfacev1.Outcome{surfacev1.OutcomeBlocked, surfacev1.OutcomeNeedsAPerson}},
		Risks: []surfacev1.Risk{
			{Source: surfacev1.RiskSourceRules, Reason: "the change edits .panel.yaml"},
			{Source: surfacev1.RiskSourceRules, Reason: ".panel.yaml does not parse at the change's head", Blocks: ptr(true)},
			{Source: surfacev1.RiskSourceScout, Reason: "the rules look odd", Blocks: ptr(false)},
		},
	}

	summary := compose(p, CommonMark).summary

	assert.True(t, strings.HasPrefix(summary, "# Blocked\n\nAlso needs a person.\n\n"+
		"**Blocked by Panel's rules:** \\.panel\\.yaml does not parse at the change's head.\n\n"), summary)
	assert.Contains(t, summary, "## Risks\n\n- the change edits \\.panel\\.yaml *— left to a person by the rules*\n- the rules look odd *— raised by the Scout*\n")
	assert.Equal(t, 1, strings.Count(summary, "does not parse"), "said once, with the verdict")
}

func TestCompose_RisksThatAllBlockLeaveNoRisksSection(t *testing.T) {
	p := surfacev1.Publication{
		Verdict: surfacev1.Verdict{Outcome: surfacev1.OutcomeBlocked, Holds: []surfacev1.Outcome{surfacev1.OutcomeBlocked}},
		Risks:   []surfacev1.Risk{{Source: surfacev1.RiskSourceRules, Reason: "the rules do not parse", Blocks: ptr(true)}},
	}

	summary := compose(p, CommonMark).summary

	assert.Contains(t, summary, "**Blocked by Panel's rules:** the rules do not parse.")
	assert.NotContains(t, summary, "## Risks")
}
