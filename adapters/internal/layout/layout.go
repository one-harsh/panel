package layout

import (
	"cmp"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// Collapsed where a Markdown reader can fold the details away; not collapsed
// where nothing folds, as in a terminal.
func Markdown(publication surfacev1.Publication, profile Profile, collapsed bool) string {
	return document(compose(publication, profile), valueOf(publication.Trailer), collapsed, profile)
}

// What one finding says, for the thread that holds it.
func Thread(finding surfacev1.Finding, closed []surfacev1.ClosedFinding, profile Profile) string {
	return literal(pinnedAt(finding, profile) + threadOf(finding, profile) + linkBack(finding, closed, profile))
}

// A thread can be a finding's only place on the diff, so it says too when its
// lines are of an earlier head.
func pinnedAt(finding surfacev1.Finding, profile Profile) string {
	if !profile.host.Pinned(finding) {
		return ""
	}
	return "*Lines" + profile.host.asOf(profile.host.PlacedAt(finding)) + ": git could not follow them to this head.*\n\n"
}

func RiskThread(risk surfacev1.Risk, closed []surfacev1.ClosedRisk, profile Profile) string {
	said := "**Risk for a person to weigh**\n\n" + profile.inline(risk.Reason)
	if again := raisedAgain(risk, closed, profile); again != "" {
		said += "\n\n*Raised again: " + again + "*"
	}
	return literal(said)
}

// A thread a person resolved needs no reply: the host shows who resolved it.
func RiskNeedsReply(risk surfacev1.ClosedRisk) bool {
	return risk.Cause != surfacev1.ClosedRiskCauseResolvedByPerson
}

// A thread a person resolved needs no reply: the host shows who resolved it.
func NeedsReply(finding surfacev1.ClosedFinding) bool {
	return finding.Cause != surfacev1.ClosedFindingCauseResolvedByPerson
}

// What remains of a withdrawn finding is told on that finding's thread. Merged
// into a blocking finding, it needs a thread that a person can resolve.
func AdvisoryRemains(finding surfacev1.Finding) bool {
	return finding.RemainsOf != nil && finding.Severity == surfacev1.FindingSeverityAdvisory
}

// What a closed finding's thread is told, with what remains of it among the
// open ones.
func Closed(finding surfacev1.ClosedFinding, open []surfacev1.Finding, profile Profile) string {
	said := "**" + closedAs[finding.Cause] + "**"
	if at := valueOf(finding.At); at != "" {
		said += " at " + short(at)
	}
	if by := valueOf(finding.By); by != "" && finding.Cause == surfacev1.ClosedFindingCauseAccepted {
		said += " by " + profile.inline(by)
	}
	said += "."
	if concurs := finding.Concurs; concurs != nil && *concurs {
		said += " Panel agrees it is harmless."
	} else if concurs != nil {
		said += " Panel does not agree it is harmless."
	}
	if reason := valueOf(finding.Reason); reason != "" {
		said += " " + profile.inline(reason)
	}
	for _, left := range open {
		if AdvisoryRemains(left) && *left.RemainsOf == finding.ID {
			said += "\n\n**What remains, as an advisory:** " + profile.inline(left.Substance.Problem)
		}
	}
	return literal(said)
}

// What the thread of a finding with reopen is told at the head reviewed. A
// thread the adapter could not reopen is not said to be reopened.
func Reopened(finding surfacev1.Finding, head surfacev1.Revision, reopened bool, profile Profile) string {
	said := "**Still holds** at " + short(head) + "."
	if reopened {
		said = "**Reopened** at " + short(head) + ": this still holds."
	}
	if reason := valueOf(finding.Reason); reason != "" {
		said += " " + profile.inline(reason)
	}
	return literal(said)
}

// What the thread of a risk with reopen is told at the head reviewed, with
// Panel's answer to a reply on it where there is one, then the risk as it now
// reads. A thread the adapter could not reopen is not said to be reopened.
func ReopenedRisk(risk surfacev1.Risk, head surfacev1.Revision, reopened bool, profile Profile) string {
	why := valueOf(risk.ReopenReason)
	said := "**Still holds** at " + short(head) + "."
	if reopened {
		said = "**Reopened** at " + short(head) + ": " + profile.inline(cmp.Or(why, "this still stands")) + "."
	} else if why != "" {
		r, size := utf8.DecodeRuneInString(why)
		said += " " + profile.inline(string(unicode.ToUpper(r))+why[size:]) + "."
	}
	if risk.Answer != nil {
		said += " " + profile.inline(risk.Answer.Reason)
	}
	return literal(said + "\n\n" + profile.inline(risk.Reason))
}

// What the thread of a finding with moved_from is told, linking where its code
// is at the head reviewed. A finding with reopen or answer is told in the same
// reply why it still holds, and whether its thread was reopened.
func Moved(finding surfacev1.Finding, reopened bool, profile Profile) string {
	said := "This finding's code moved: it is now at " + profile.linkedPlace(finding.Anchor, profile.host.PlacedAt(finding)) + "."
	if valueOf(finding.Reopen) {
		said = Reopened(finding, profile.host.Reviewed, reopened, profile) + "\n\n" + said
	} else if finding.Answer != nil {
		said = AnsweredFinding(*finding.Answer, profile.host.Reviewed, profile) + "\n\n" + said
	}
	return literal(said)
}

// What the thread of a finding is told when a reply on it does not settle it.
func AnsweredFinding(answer surfacev1.Answer, head surfacev1.Revision, profile Profile) string {
	return literal("**Still holds** at " + short(head) + ". " + profile.inline(answer.Reason))
}

// What the thread of a risk is told when a reply on it does not settle it.
func AnsweredRisk(answer surfacev1.Answer, head surfacev1.Revision, profile Profile) string {
	return literal("**Still a risk** at " + short(head) + ". " + profile.inline(answer.Reason))
}

// What a thread is told once someone else edited its comment. fresh is the
// comment that opens the thread now used instead, at address.
func Continued(fresh, address string) string {
	kind := "finding"
	if _, risk := RiskOf(fresh); risk {
		kind = "risk"
	}
	return "Someone edited this comment, so I no longer rely on this thread. The " + kind + " continues [here](" + address + "). " +
		"I'm leaving this one open so the earlier discussion stays easy to find. The author or a maintainer can resolve it.\n\n" + ContinuedMarker
}

// What a closed risk's thread is told.
func ClosedRisk(risk surfacev1.ClosedRisk, profile Profile) string {
	return literal("**No longer a risk** at " + short(risk.At) + ": " + settledAs(risk, profile) + whyWithdrawn(risk, profile) + ".")
}

// Where a finding points, shown as code.
func Place(anchor surfacev1.Anchor) string { return code(place(anchor)) }

func Verdict(outcome surfacev1.Outcome) string { return outcomes[outcome] }

func document(report composed, trailer string, collapsed bool, profile Profile) string {
	var b strings.Builder
	b.WriteString(report.summary)
	for _, details := range []section{report.closed, report.details} {
		if details.body == "" {
			continue
		}
		if collapsed {
			fmt.Fprintf(&b, "\n\n<details>\n<summary>%s</summary>\n\n%s\n\n</details>", profile.plain(details.title), details.body)
		} else {
			fmt.Fprintf(&b, "\n\n## %s\n\n%s", profile.plain(details.title), details.body)
		}
	}
	// In one document, what blocks is never found among the advisories.
	// Nothing is silently lost: a thread that is not blocking is advisory.
	var blocking, advisory []thread
	apart := ""
	for _, thread := range report.threads {
		if profile.host.Threaded[thread.finding] {
			apart = ", not on a line"
			continue
		}
		if thread.severity == surfacev1.FindingSeverityBlocking {
			blocking = append(blocking, thread)
		} else {
			advisory = append(advisory, thread)
		}
	}
	for _, group := range []struct {
		title   string
		threads []thread
	}{{"Blocking", blocking}, {"Advisory", advisory}} {
		if len(group.threads) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n\n## %s%s (%d)\n", group.title, apart, len(group.threads))
		for _, thread := range group.threads {
			fmt.Fprintf(&b, "\n### %s\n\n%s\n", profile.linkedPlace(thread.anchor, thread.at), thread.body)
		}
	}
	document := b.String()
	if trailer != "" {
		document = strings.TrimRight(document, "\n")
		if collapsed {
			document += "\n\n<sub>" + trailer + "</sub>"
		} else {
			document += "\n\n*" + trailer + "*"
		}
	}
	// Whatever reaches a reader, a review's text never carries a control
	// character to their screen.
	return literal(document) + "\n"
}
