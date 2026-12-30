package layout

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

var laidOut = composed{
	summary: "# Blocked\n\nOne unrounded amount.",
	threads: []thread{
		{severity: surfacev1.FindingSeverityAdvisory, anchor: wholeChange, body: "**Problem.** Y is untested."},
		{severity: surfacev1.FindingSeverityBlocking, anchor: lines("app/orders.py", 2, 3), body: "**Problem.** Not rounded."},
		{anchor: file("app/x.py"), body: "**Problem.** Z is untested."},
	},
}

func TestDocument_TheSummaryThenEachThreadUnderItsPlaceWhatBlocksFirstAndNoneLeftOut(t *testing.T) {
	assert.Equal(t, "# Blocked\n\nOne unrounded amount.\n\n## Blocking (1)\n"+
		"\n### `app/orders.py:2–3`\n\n**Problem.** Not rounded.\n"+
		"\n\n## Advisory (2)\n"+
		"\n### `the change as a whole`\n\n**Problem.** Y is untested.\n"+
		"\n### `app/x.py`\n\n**Problem.** Z is untested.\n\n", document(laidOut, "", true, CommonMark))
	assert.Equal(t, "# Approvable\n", document(composed{summary: "# Approvable"}, "", true, CommonMark))
}

func TestDocument_AGroupWithNoThreadsHasNoHeading(t *testing.T) {
	blocking, advisory := laidOut.threads[1], laidOut.threads[0]

	onlyBlocking := document(composed{summary: "# Blocked", threads: []thread{blocking}}, "", true, CommonMark)
	onlyAdvisory := document(composed{summary: "# Approvable, with advisories", threads: []thread{advisory}}, "", true, CommonMark)

	assert.Equal(t, "# Blocked\n\n## Blocking (1)\n\n### `app/orders.py:2–3`\n\n**Problem.** Not rounded.\n\n", onlyBlocking)
	assert.Equal(t, "# Approvable, with advisories\n\n## Advisory (1)\n\n### `the change as a whole`\n\n**Problem.** Y is untested.\n\n", onlyAdvisory)
}

func TestDocument_NothingInItCanDriveAReadersTerminal(t *testing.T) {
	document := document(composed{summary: "# Blocked\n\nx" + clearScreen + " " + controlSequenceByte + "31m" + bell + " y"}, "", true, CommonMark)

	assert.NotContains(t, document, escape)
	assert.NotContains(t, document, bell)
	assert.NotContains(t, document, controlSequenceByte)
}

func TestDocument_AProposalsCodeIsKeptAsWritten(t *testing.T) {
	proposal := "```html\n<p>Fish &#38; chips</p>\n```"

	document := document(composed{summary: "# Blocked", threads: []thread{{anchor: wholeChange, body: proposal}}}, "", true, CommonMark)

	assert.Contains(t, document, proposal)
}

// The details follow the summary, folded away where a Markdown reader can open
// them, and laid out plainly where nothing folds.
func TestDocument_TheDetailsFollowTheSummaryFoldedOrPlain(t *testing.T) {
	report := composed{summary: "# Approvable", details: section{title: "Usage *per* persona", body: "| a |"}}

	assert.Equal(t, "# Approvable\n\n<details>\n<summary>Usage \\*per\\* persona</summary>\n\n| a |\n\n</details>\n", document(report, "", true, CommonMark))
	assert.Equal(t, "# Approvable\n\n## Usage \\*per\\* persona\n\n| a |\n", document(report, "", false, CommonMark))
}

// The closed findings are a block of their own under their count, before
// the usage, folded where a Markdown reader can open it and plain where
// nothing folds.
func TestDocument_TheClosedFindingsFoldUnderTheirCount(t *testing.T) {
	report := composed{
		summary: "# Approvable",
		closed:  section{title: "1 earlier finding closed", body: "- Fixed, at `7e1d000`"},
		details: section{title: "Usage per persona", body: "| a |"},
	}

	assert.Equal(t, "# Approvable\n\n<details>\n<summary>1 earlier finding closed</summary>\n\n- Fixed, at `7e1d000`\n\n</details>"+
		"\n\n<details>\n<summary>Usage per persona</summary>\n\n| a |\n\n</details>\n", document(report, "", true, CommonMark))
	assert.Equal(t, "# Approvable\n\n## 1 earlier finding closed\n\n- Fixed, at `7e1d000`\n\n## Usage per persona\n\n| a |\n",
		document(report, "", false, CommonMark))
}

// The operator's line ends the review, after every thread, set apart small
// where a Markdown reader sees it and in italics where nothing is smaller.
func TestDocument_TheTrailerEndsTheReview(t *testing.T) {
	report := composed{
		summary: "# Approvable, with advisories",
		threads: []thread{{severity: surfacev1.FindingSeverityAdvisory, anchor: wholeChange, body: "Z"}},
	}
	trailer := "powered by [GraphN](https://graphn.ai)" + bell

	assert.True(t, strings.HasSuffix(document(report, trailer, true, CommonMark), "Z\n\n<sub>powered by [GraphN](https://graphn.ai)"+replaced+"</sub>\n"))
	assert.True(t, strings.HasSuffix(document(report, trailer, false, CommonMark), "Z\n\n*powered by [GraphN](https://graphn.ai)"+replaced+"*\n"))
}

func TestMarkdown_ComposesThePublicationIntoOneDocument(t *testing.T) {
	p := publication()
	p.Trailer = ptr("powered by GLM 5.3")

	assert.Equal(t, document(compose(p, CommonMark), "powered by GLM 5.3", true, CommonMark), Markdown(p, CommonMark, true))
	assert.Equal(t, document(compose(p, CommonMark), "powered by GLM 5.3", false, CommonMark), Markdown(p, CommonMark, false))
}

func TestMarkdown_TheAdaptersNoticeFollowsTheVerdictAndIsLeftOutWhenEmpty(t *testing.T) {
	p := surfacev1.Publication{Verdict: surfacev1.Verdict{Outcome: surfacev1.OutcomeBlocked, Holds: []surfacev1.Outcome{surfacev1.OutcomeIncomplete}}, Summary: "Fine"}

	assert.True(t, strings.HasPrefix(Markdown(p, GitHub.On(Host{Notice: "The host can't."}), true), "# Blocked\n\nAlso incomplete.\n\nThe host can't.\n\nFine"))
	assert.True(t, strings.HasPrefix(Markdown(p, GitHub.On(Host{}), true), "# Blocked\n\nAlso incomplete.\n\nFine"))
}

func blocking(id string, anchor surfacev1.Anchor) surfacev1.Finding {
	return surfacev1.Finding{ID: id, Severity: surfacev1.FindingSeverityBlocking, Anchor: anchor, Substance: surfacev1.Substance{Problem: id + " drifts", Impact: "x", Remedy: "y"}}
}

// Nothing is silently lost: a finding on a thread of its own is still counted
// in the review, and one with none is still set out there.
func TestMarkdown_AFindingOnItsOwnThreadIsCountedAndToldThere(t *testing.T) {
	advisory := func(id string) surfacev1.Finding {
		found := blocking(id, lines("a.py", 1, 2))
		found.Severity = surfacev1.FindingSeverityAdvisory
		return found
	}
	p := publication()
	p.Findings = []surfacev1.Finding{blocking("held", lines("a.py", 4, 6)), blocking("left", lines("b.py", 4, 6)), advisory("one"), advisory("two"), advisory("three")}
	host := Host{
		Threaded: map[string]bool{"held": true, "one": true, "two": true},
		LinkTo:   func(anchor surfacev1.Anchor, _ surfacev1.Revision) string { return "https://host/" + *anchor.Path },
		Reviewed: "9f2c000aaaa", ReviewedAt: "https://host/commit",
	}

	got := Markdown(p, GitHub.On(host), true)

	assert.Contains(t, got, "- **Blocking** · `a.py:4–6`: held drifts\n- **Blocking** · `b.py:4–6`: left drifts\n")
	assert.Contains(t, got, "3 advisories, each in its own thread or set out below.")
	assert.Contains(t, got, "## Blocking, not on a line (1)\n\n### [`b.py:4–6`](https://host/b.py)\n")
	assert.Contains(t, got, "## Advisory, not on a line (1)\n")
	assert.Equal(t, 2, strings.Count(got, "**Problem.**"))
	assert.Contains(t, got, "Reviewed [`9f2c000`](https://host/commit)")

	host.Threaded["three"] = true
	assert.Contains(t, Markdown(p, GitHub.On(host), true), "3 advisories, each in its own thread.")

	p.Findings = []surfacev1.Finding{advisory("one")}
	assert.Contains(t, Markdown(p, GitHub.On(host), true), "1 advisory, in its own thread.")
}

func TestThread_SaysAllOfAFindingAsItsReviewWould(t *testing.T) {
	found := surfacev1.Finding{Severity: surfacev1.FindingSeverityBlocking, Anchor: wholeChange,
		Substance: surfacev1.Substance{Problem: "Ask @ada" + bell, Impact: "x", Remedy: "y", Proposal: ptr("total = 1")}}

	assert.Equal(t, "**Blocking**\n\n**Problem.** Ask @\u200bada"+replaced+"\n\n**Impact.** x\n\n**Remedy.** y\n\n**Proposal.** total = 1", Thread(found, nil, GitHub))
}

func TestThread_AProposalOfSeveralLinesIsABlockOfCode(t *testing.T) {
	found := surfacev1.Finding{Severity: surfacev1.FindingSeverityAdvisory, Anchor: wholeChange,
		Substance: surfacev1.Substance{Problem: "x", Impact: "y", Remedy: "z", Proposal: ptr("if a {\n\treturn b_c\n}\n")}}

	assert.True(t, strings.HasSuffix(Thread(found, nil, GitHub), "**Remedy.** z\n\n```\nif a {\n\treturn b_c\n}\n```"))
}

func TestClosed_SaysWhatFixedTheFindingAsTextAndTheHeadItCountedAt(t *testing.T) {
	at, reason := surfacev1.Revision("9f2c0000"), "It rounds <!-- once."
	finding := surfacev1.ClosedFinding{Cause: surfacev1.ClosedFindingCauseFixed}

	assert.Equal(t, "**Fixed**.", Closed(finding, nil, CommonMark))

	finding.At, finding.Reason = &at, &reason
	assert.Equal(t, "**Fixed** at `9f2c000`. "+CommonMark.inline(reason), Closed(finding, nil, CommonMark))
}

func TestClosed_SaysWhatRemainsOfAWithdrawnFindingAsText(t *testing.T) {
	finding := surfacev1.ClosedFinding{ID: "f1", Cause: surfacev1.ClosedFindingCauseWithdrawn, Reason: ptr("The caller rounds")}
	left := func(of *string, severity surfacev1.FindingSeverity, problem string) surfacev1.Finding {
		return surfacev1.Finding{RemainsOf: of, Severity: severity, Substance: surfacev1.Substance{Problem: problem, Impact: "x", Remedy: "y"}}
	}
	open := []surfacev1.Finding{
		left(ptr("f1"), surfacev1.FindingSeverityAdvisory, "Ask @ada"), left(ptr("f2"), surfacev1.FindingSeverityAdvisory, "Another's"),
		left(ptr("f1"), surfacev1.FindingSeverityBlocking, "Merged"), left(nil, surfacev1.FindingSeverityAdvisory, "New"),
	}

	assert.Equal(t, "**Withdrawn**. The caller rounds\n\n**What remains, as an advisory:** Ask @\u200bada", Closed(finding, open, GitHub))
}

func TestMarkdown_WhatRemainsOfAWithdrawnFindingNamesItAndLinksItsThread(t *testing.T) {
	p := publication()
	left := advisory()
	left.RemainsOf = ptr("e1")
	p.Findings = []surfacev1.Finding{left}
	p.Closed = []surfacev1.ClosedFinding{{ID: "e1", Cause: surfacev1.ClosedFindingCauseWithdrawn, Anchor: lines("a.py", 4, 6), Problem: "It drifts."}}

	assert.Contains(t, Markdown(p, CommonMark, false), "**Remedy.** Test Y\\.\n\n*What remains of a withdrawn finding on* `a.py:4–6`\n")
	host := Host{Threads: map[string]string{"e1": "https://host/thread"}}
	linked := "*What remains of a withdrawn finding on* [`a.py:4–6`](https://host/thread)"
	assert.Contains(t, Markdown(p, GitHub.On(host), true), linked+"\n")
	assert.True(t, strings.HasSuffix(Thread(left, p.Closed, GitHub.On(host)), "\n\n"+linked), "a thread of its own says so too")
}

func TestThread_AnIssueRaisedAgainNamesTheEarlierFindingAndHowItClosed(t *testing.T) {
	again := advisory()
	again.RecursOf = ptr("e1")
	closed := []surfacev1.ClosedFinding{{ID: "e0", Anchor: wholeChange}, {ID: "e1", Cause: surfacev1.ClosedFindingCauseResolvedByPerson, Anchor: lines("a.py", 4, 6)}}
	host := Host{Threads: map[string]string{"e1": "https://host/thread"}}

	assert.True(t, strings.HasSuffix(Thread(again, closed, CommonMark), "\n\n*Raised again: an earlier finding on* `a.py:4–6` *was resolved by a person*"))
	assert.True(t, strings.HasSuffix(Thread(again, closed, GitHub.On(host)), "\n\n*Raised again: an earlier finding on* [`a.py:4–6`](https://host/thread) *was resolved by a person*"))
}

func TestReopened_SaysTheThreadIsReopenedOnlyWhereItIs(t *testing.T) {
	finding := advisory()
	finding.Reason = ptr("Ask @ann <!-- why.")

	assert.Equal(t, "**Reopened** at `9f2c000`: this still holds. Ask @\u200bann "+GitHub.inline("<!-- why."), Reopened(finding, "9f2c0000", true, GitHub))
	assert.Equal(t, "**Still holds** at `9f2c000`. Ask @\u200bann "+GitHub.inline("<!-- why."), Reopened(finding, "9f2c0000", false, GitHub))
}

func TestReopenedRisk_SaysWhyItStillStandsThenTheRisk(t *testing.T) {
	why := "its lines are unchanged since 41ab2c9, so this still stands"
	risk := surfacev1.Risk{Source: surfacev1.RiskSourceScout, Reason: "Drops @ann's totals.", ReopenReason: &why}
	then := "\n\n" + GitHub.inline(risk.Reason)

	assert.Equal(t, "**Reopened** at `9f2c000`: "+GitHub.inline(why)+"."+then, ReopenedRisk(risk, "9f2c0000", true, GitHub))
	assert.Equal(t, "**Still holds** at `9f2c000`. "+GitHub.inline("I"+why[1:])+"."+then, ReopenedRisk(risk, "9f2c0000", false, GitHub))
	risk.ReopenReason = nil
	assert.Equal(t, "**Reopened** at `9f2c000`: this still stands."+then, ReopenedRisk(risk, "9f2c0000", true, GitHub))
	assert.Equal(t, "**Still holds** at `9f2c000`."+then, ReopenedRisk(risk, "9f2c0000", false, GitHub))
	risk.Answer = &surfacev1.Answer{To: "1", Reason: "Ask @ann <!-- why."}
	assert.Equal(t, "**Reopened** at `9f2c000`: this still stands. "+GitHub.inline(risk.Answer.Reason)+then, ReopenedRisk(risk, "9f2c0000", true, GitHub))
	assert.Equal(t, "**Still a risk** at `9f2c000`. "+GitHub.inline(risk.Answer.Reason), AnsweredRisk(*risk.Answer, "9f2c0000", GitHub))
}

func TestMoved_LinksWhereTheCodeIsAtTheHeadAndSaysWhyAReopenedOneHolds(t *testing.T) {
	reviewed := surfacev1.Revision("9f2c0000")
	finding := blocking("moved", lines("app/tax.py", 2, 3))
	finding.PlacedAt = &reviewed
	host := Host{Reviewed: reviewed, LinkTo: func(anchor surfacev1.Anchor, at surfacev1.Revision) string {
		return "https://host/" + string(at) + "/" + *anchor.Path
	}}

	assert.Equal(t, "This finding's code moved: it is now at [`app/tax.py:2–3`](https://host/9f2c0000/app/tax.py).", Moved(finding, true, GitHub.On(host)))
	finding.Answer = &surfacev1.Answer{To: "1", Reason: "Y is unchecked."}
	assert.Equal(t, "**Still holds** at `9f2c000`. Y is unchecked\\.\n\nThis finding's code moved: it is now at [`app/tax.py:2–3`](https://host/9f2c0000/app/tax.py).",
		Moved(finding, false, GitHub.On(host)), "a reply on it is answered in the same reply")
	finding.Reopen, finding.Reason = ptr(true), ptr("Y is unchecked.")
	assert.Equal(t, "**Reopened** at `9f2c000`: this still holds. Y is unchecked\\.\n\nThis finding's code moved: it is now at [`app/tax.py:2–3`](https://host/9f2c0000/app/tax.py).",
		Moved(finding, true, GitHub.On(host)), "one reply says both")
	assert.Equal(t, "**Still holds** at `9f2c000`. Y is unchecked\\.\n\nThis finding's code moved: it is now at [`app/tax.py:2–3`](https://host/9f2c0000/app/tax.py).",
		Moved(finding, false, GitHub.On(host)), "a thread not reopened is not said to be")
}

func TestMovedMarker_NamesTheHeadAndIsToldApartFromAThreadsMarker(t *testing.T) {
	marker := MovedMarker("9f2c0000")
	assert.Equal(t, "<!-- panel:moved:9f2c0000 -->", marker)
	assert.True(t, TellsMove("Moved.\n\n"+marker))
	assert.False(t, TellsMove("Fixed.\n\n"+ThreadMarker("p1-correctness-1")))
}

func TestClosed_AnAcceptedFindingSaysByWhomAndWhetherPanelAgrees(t *testing.T) {
	at, by, reason := surfacev1.Revision("9f2c0000"), "@ann", "The author calls it rare."
	finding := surfacev1.ClosedFinding{Cause: surfacev1.ClosedFindingCauseAccepted, At: &at, By: &by, Reason: &reason}

	assert.Equal(t, "**Accepted** at `9f2c000` by @\u200bann. The author calls it rare\\.", Closed(finding, nil, GitHub), "an answer not given is not made up")
	finding.Concurs = ptr(false)
	assert.Equal(t, "**Accepted** at `9f2c000` by @\u200bann. Panel does not agree it is harmless. The author calls it rare\\.", Closed(finding, nil, GitHub))
	finding.Concurs = ptr(true)
	assert.Contains(t, Closed(finding, nil, GitHub), " Panel agrees it is harmless. ")
}

func TestMarkdown_AFindingIsLinkedAtTheHeadItIsPlacedAtAndSaidToBeAsOfAnEarlierOne(t *testing.T) {
	earlier, reviewed := surfacev1.Revision("41ab2c9aaaa"), surfacev1.Revision("9f2c000aaaa")
	pinned, followed := blocking("pinned", lines("a.py", 4, 6)), blocking("followed", lines("b.py", 7, 8))
	pinned.PlacedAt, followed.RaisedAt, followed.PlacedAt = &earlier, &earlier, &reviewed
	p := publication()
	p.Findings = []surfacev1.Finding{pinned, followed}
	host := Host{
		LinkTo: func(anchor surfacev1.Anchor, at surfacev1.Revision) string {
			return "https://host/" + string(at) + "/" + *anchor.Path
		},
		Reviewed: reviewed,
	}

	got := Markdown(p, GitHub.On(host), true)

	assert.Contains(t, got, "- **Blocking** · `a.py:4–6` as of `41ab2c9`: pinned drifts\n")
	assert.Contains(t, got, "### [`a.py:4–6`](https://host/41ab2c9aaaa/a.py) as of `41ab2c9`\n")
	assert.Contains(t, got, "### [`b.py:7–8`](https://host/9f2c000aaaa/b.py)\n", "git followed it to the head reviewed")
}

func TestThread_SaysWhenItsLinesAreOfAnEarlierHead(t *testing.T) {
	earlier, reviewed := surfacev1.Revision("41ab2c9aaaa"), surfacev1.Revision("9f2c000aaaa")
	pinned, whole := blocking("pinned", lines("a.py", 4, 6)), blocking("whole", surfacev1.Anchor{Kind: surfacev1.AnchorKindChange})
	pinned.PlacedAt, whole.RaisedAt = &earlier, &earlier
	profile := GitHub.On(Host{Reviewed: reviewed})

	assert.True(t, strings.HasPrefix(Thread(pinned, nil, profile), "*Lines as of `41ab2c9`: git could not follow them to this head.*\n\n"))
	assert.Equal(t, reviewed, profile.host.PlacedAt(whole), "the change as a whole is at every head")
	assert.False(t, strings.HasPrefix(Thread(whole, nil, profile), "*Lines"))
}
