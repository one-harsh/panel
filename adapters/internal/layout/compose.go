package layout

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

type composed struct {
	summary string
	// For a reader who wants them, so a layout may tuck them away.
	closed  section
	details section
	threads []thread
}

type section struct {
	title, body string
}

type thread struct {
	finding  string
	severity surfacev1.FindingSeverity
	anchor   surfacev1.Anchor
	at       surfacev1.Revision
	body     string
}

var outcomes = map[surfacev1.Outcome]string{
	surfacev1.OutcomeBlocked:                  "Blocked",
	surfacev1.OutcomeNeedsAPerson:             "Needs a person",
	surfacev1.OutcomeIncomplete:               "Incomplete",
	surfacev1.OutcomeApprovableWithAdvisories: "Approvable, with advisories",
	surfacev1.OutcomeApprovableClean:          "Approvable",
}

// Everything shown is rendered from the publication, for the people reading
// the review rather than as a copy of it: identifiers and every lens's own
// wording of a merged finding stay in the publication. The summary accounts
// for every finding but never holds the only copy of one: each also has its
// thread.
// What Panel reads is data, so every word a model or a file wrote is shown as
// text and can never become the report's own structure, such as a verdict.
func compose(publication surfacev1.Publication, profile Profile) composed {
	findings := slices.Clone(publication.Findings)
	slices.SortStableFunc(findings, func(a, b surfacev1.Finding) int {
		return rank(a.Severity) - rank(b.Severity)
	})

	var b strings.Builder
	verdict(&b, publication.Verdict, publication.Risks, profile)
	if publication.Summary != "" {
		fmt.Fprintf(&b, "%s\n\n", profile.inline(publication.Summary))
	}
	threaded, unthreaded := toldHere(publication, profile.host)
	listFindings(&b, findings, profile)
	countClosed(&b, threaded, profile)
	listRisks(&b, publication, profile)
	listShortfalls(&b, publication.Shortfalls, profile)
	listExcluded(&b, publication.Excluded, profile)
	listNotApplied(&b, publication.RulesNotApplied, profile)
	listUsage(&b, publication, profile)

	report := composed{summary: strings.TrimSpace(b.String()), closed: closedFindings(unthreaded, len(threaded) > 0, profile),
		details: usagePerPersona(publication.Usage, valueOf(publication.Currency), profile)}
	for _, finding := range findings {
		report.threads = append(report.threads, thread{finding: finding.ID, severity: finding.Severity, anchor: finding.Anchor, at: profile.host.PlacedAt(finding), body: threadOf(finding, profile) + linkBack(finding, publication.Closed, profile)})
	}
	return report
}

func linkBack(finding surfacev1.Finding, closed []surfacev1.ClosedFinding, profile Profile) string {
	said := ""
	for _, earlier := range closed {
		place := linked(Place(earlier.Anchor), profile.host.Threads[earlier.ID])
		if earlier.ID == valueOf(finding.RemainsOf) {
			said += "\n\n*What remains of a withdrawn finding on* " + place
		}
		if earlier.ID == valueOf(finding.RecursOf) {
			said += "\n\n*Raised again: an earlier finding on* " + place + " *was " + strings.ToLower(causeOf(earlier, profile)) + "*"
		}
	}
	return said
}

func rank(severity surfacev1.FindingSeverity) int {
	if severity == surfacev1.FindingSeverityBlocking {
		return 0
	}
	return 1
}

func verdict(b *strings.Builder, v surfacev1.Verdict, risks []surfacev1.Risk, profile Profile) {
	// The protocol's session refuses a publish whose outcome the contract does
	// not list, before it reaches the adapter, and a new outcome is a new
	// major version, so every outcome laid out here has its heading.
	fmt.Fprintf(b, "# %s\n\n", outcomes[v.Outcome])
	var also []string
	for _, holds := range v.Holds {
		if holds != v.Outcome {
			also = append(also, strings.ToLower(outcomes[holds]))
		}
	}
	if len(also) > 0 {
		fmt.Fprintf(b, "Also %s.\n\n", strings.Join(also, ", "))
	}
	// What the rules block on is no risk for a person to weigh but a fact
	// Panel checked, so it is said with the verdict it decides.
	for _, risk := range risks {
		if blocks(risk) {
			fmt.Fprintf(b, "**Blocked by Panel's rules:** %s.\n\n", profile.inline(risk.Reason))
		}
	}
	if profile.host.Notice != "" {
		fmt.Fprintf(b, "%s\n\n", profile.host.Notice)
	}
}

func blocks(risk surfacev1.Risk) bool {
	return risk.Blocks != nil && *risk.Blocks
}

// A lens is named to the reader only where it changes how they act on a
// finding, as a security finding is triaged apart from the rest; which lens
// raised any other is Panel's own concern, kept in the publication.
var shown = map[string]string{
	"security": "Security",
}

// A merged finding takes the label of every lens that raised it, so security
// is named even when another lens wrote the merge.
func labelsOf(finding surfacev1.Finding) string {
	lenses := []string{finding.Lens}
	for _, origin := range finding.MergedFrom {
		lenses = append(lenses, origin.Lens)
	}
	var labels []string
	for _, lens := range lenses {
		if label, ok := shown[lens]; ok && !slices.Contains(labels, label) {
			labels = append(labels, label)
		}
	}
	return strings.Join(labels, ", ")
}

// The same rule the summary counts by and the layout groups by: whatever is
// not blocking is advisory, so a thread is never labelled one way and counted
// another.
func severityOf(finding surfacev1.Finding) string {
	if finding.Severity == surfacev1.FindingSeverityBlocking {
		return "Blocking"
	}
	return "Advisory"
}

func tagged(label string) string {
	if label == "" {
		return ""
	}
	return " · " + label
}

// What blocks is spelled out. An advisory finding is only counted, since its
// thread says the rest, and a security one is also named by its file.
func listFindings(b *strings.Builder, findings []surfacev1.Finding, profile Profile) {
	b.WriteString("## Findings\n\n")
	var advisories []surfacev1.Finding
	for _, finding := range findings {
		if finding.Severity != surfacev1.FindingSeverityBlocking {
			advisories = append(advisories, finding)
			continue
		}
		since := ""
		if profile.host.raisedEarlier(finding) {
			since = " · still open"
		}
		address, threaded := profile.host.Threads[finding.ID]
		fmt.Fprintf(b, "- **%s**%s%s · %s: %s", severityOf(finding), tagged(labelsOf(finding)), since,
			linked(Place(finding.Anchor), address)+profile.host.asOf(profile.host.PlacedAt(finding)), profile.inline(finding.Substance.Problem))
		// An earlier review wrote its thread, which may not name a place
		// that this review added.
		if also := alsoRaisedOn(finding, profile); threaded && also != "" {
			b.WriteString(" ")
			b.WriteString(also)
		}
		b.WriteString("\n")
	}
	switch len(advisories) {
	case 0:
		if len(findings) == 0 {
			b.WriteString("No findings.\n")
		}
	case len(findings):
		b.WriteString("No blocking findings.\n")
	}
	b.WriteString("\n")
	countAdvisories(b, advisories, profile)
}

func countAdvisories(b *strings.Builder, advisories []surfacev1.Finding, profile Profile) {
	if len(advisories) == 0 {
		return
	}
	earlier, threaded := 0, 0
	var files []string
	wholeChange := false
	for _, finding := range advisories {
		if profile.host.raisedEarlier(finding) {
			earlier++
		}
		if profile.host.Threaded[finding.ID] {
			threaded++
		}
		path := valueOf(finding.Anchor.Path)
		switch {
		case labelsOf(finding) == "":
		case path == "":
			wholeChange = true
		case !slices.Contains(files, code(path)):
			files = append(files, code(path))
		}
	}
	told := "in its own thread or set out below"
	switch threaded {
	case 0:
		told = "set out below"
	case len(advisories):
		told = "in its own thread"
	}
	if len(advisories) > 1 {
		told = "each " + told
	}
	fmt.Fprintf(b, "%s, %s.", newAndEarlier(len(advisories)-earlier, earlier), told)
	var where []string
	if len(files) > 0 {
		where = append(where, "in "+strings.Join(files, ", "))
	}
	if wholeChange {
		where = append(where, "on the change as a whole")
	}
	if len(where) > 0 {
		fmt.Fprintf(b, " Security among them: %s.", strings.Join(where, ", and "))
	}
	b.WriteString("\n\n")
}

func newAndEarlier(fresh, earlier int) string {
	advisories := func(count int) string {
		if count == 1 {
			return "advisory"
		}
		return "advisories"
	}
	from := "from earlier reviews"
	if earlier == 1 {
		from = "from an earlier review"
	}
	switch {
	case earlier == 0:
		return fmt.Sprintf("%d %s", fresh, advisories(fresh))
	case fresh == 0:
		return fmt.Sprintf("%d %s %s", earlier, advisories(earlier), from)
	}
	return fmt.Sprintf("%d new %s and %d %s", fresh, advisories(fresh), earlier, from)
}

// Closed lists every closure of the change, and each review tells only those
// counted or found again at its own head.
func toldHere(publication surfacev1.Publication, host Host) (threaded, unthreaded []surfacev1.ClosedFinding) {
	for _, finding := range publication.Closed {
		at := valueOf(finding.At)
		_, hasThread := host.Threads[finding.ID]
		atRisk := slices.ContainsFunc(publication.Risks, func(risk surfacev1.Risk) bool { return valueOf(risk.Finding) == finding.ID })
		switch {
		// Nothing is silently lost: with no head recorded, an earlier review
		// may not have told it.
		case at == "":
			unthreaded = append(unthreaded, finding)
		// The risk names only the place, so with no thread the person asked to
		// approve reads the problem here, at every review.
		case atRisk && !hasThread:
			unthreaded = append(unthreaded, finding)
		case at != host.Reviewed && !host.foundAgain(finding):
		case hasThread:
			threaded = append(threaded, finding)
		default:
			unthreaded = append(unthreaded, finding)
		}
	}
	return threaded, unthreaded
}

func countClosed(b *strings.Builder, told []surfacev1.ClosedFinding, profile Profile) {
	at := short(profile.host.Reviewed)
	// One closed and found again in the same review is told once, as found again.
	countByCause(b, "Closed at "+at, slices.DeleteFunc(slices.Clone(told), func(f surfacev1.ClosedFinding) bool {
		return valueOf(f.At) != profile.host.Reviewed || profile.host.foundAgain(f)
	}), profile)
	countByCause(b, "Found again at "+at+" and left closed, since the code has not changed", slices.DeleteFunc(slices.Clone(told), func(f surfacev1.ClosedFinding) bool { return !profile.host.foundAgain(f) }), profile)
}

func countByCause(b *strings.Builder, title string, closed []surfacev1.ClosedFinding, profile Profile) {
	if len(closed) == 0 {
		return
	}
	var causes []string
	places := map[string][]string{}
	for _, finding := range closed {
		cause := strings.ToLower(causeOf(finding, profile))
		if !slices.Contains(causes, cause) {
			causes = append(causes, cause)
		}
		places[cause] = append(places[cause], linked(Place(finding.Anchor), profile.host.Threads[finding.ID]))
	}
	for i, cause := range causes {
		causes[i] = fmt.Sprintf("%d %s (%s)", len(places[cause]), cause, strings.Join(places[cause], ", "))
	}
	more := "their threads"
	if len(closed) == 1 {
		more = "its thread"
	}
	fmt.Fprintf(b, "%s: %s. More on %s.\n\n", title, strings.Join(causes, ", "), more)
}

func listRisks(b *strings.Builder, publication surfacev1.Publication, profile Profile) {
	risks := slices.DeleteFunc(slices.Clone(publication.Risks), blocks)
	closed := slices.DeleteFunc(slices.Clone(publication.ClosedRisks), func(risk surfacev1.ClosedRisk) bool { return risk.At != profile.host.Reviewed })
	if len(risks)+len(closed) == 0 {
		return
	}
	b.WriteString("## Risks\n\n")
	// Who raised a risk matters to some readers, so it is said, but after it.
	// A risk the rules raise is left to a person by them, never a judgement
	// of the change, and the review says so.
	for _, risk := range risks {
		said := "raised by the Scout"
		if risk.Source == surfacev1.RiskSourceRules {
			said = "left to a person by the rules"
		}
		if again := raisedAgain(risk, publication.ClosedRisks, profile); again != "" {
			said += " again: " + again
		}
		address := cmp.Or(profile.host.Threads[valueOf(risk.ID)], profile.host.Threads[valueOf(risk.Finding)])
		fmt.Fprintf(b, "- %s%s *— %s*\n", profile.inline(risk.Reason), itsThread(address), said)
	}
	for _, risk := range closed {
		fmt.Fprintf(b, "- No longer a risk: %s%s *— %s*\n", profile.inline(risk.Risk), itsThread(profile.host.Threads[risk.ID]), settledAs(risk, profile)+whyWithdrawn(risk, profile))
	}
	b.WriteString("\n")
}

func itsThread(address string) string {
	if address == "" {
		return ""
	}
	return " (" + linked("its thread", address) + ")"
}

func raisedAgain(risk surfacev1.Risk, closed []surfacev1.ClosedRisk, profile Profile) string {
	at := slices.IndexFunc(closed, func(earlier surfacev1.ClosedRisk) bool { return earlier.ID == valueOf(risk.RecursOf) })
	if at < 0 {
		return ""
	}
	return linked("an earlier risk", profile.host.Threads[closed[at].ID]) + " here was " + settledAs(closed[at], profile) + ", and its code changed since"
}

func settledAs(risk surfacev1.ClosedRisk, profile Profile) string {
	switch by := profile.inline(valueOf(risk.By)); {
	case risk.Cause == surfacev1.ClosedRiskCauseNoLongerStands:
		return "it is no longer raised as a risk"
	case risk.Cause == surfacev1.ClosedRiskCauseResolvedByPerson && by != "":
		return "resolved by " + by
	case risk.Cause == surfacev1.ClosedRiskCauseResolvedByPerson:
		return "resolved by a person"
	case risk.Cause == surfacev1.ClosedRiskCauseWithdrawn:
		return "withdrawn by the Scout"
	}
	return profile.inline(string(risk.Cause))
}

func whyWithdrawn(risk surfacev1.ClosedRisk, profile Profile) string {
	if risk.Reason == nil {
		return ""
	}
	return ": " + profile.inline(strings.TrimSuffix(*risk.Reason, "."))
}

// Names the files and the lenses that did not finish them, so a reader knows
// where problems could still be, and of what kind.
func listShortfalls(b *strings.Builder, shortfalls []surfacev1.Shortfall, profile Profile) {
	b.WriteString("## Coverage\n\n")
	if len(shortfalls) == 0 {
		b.WriteString("Every planned examination finished.\n\n")
		return
	}
	var gaps []gap
	var others []string
	for _, shortfall := range shortfalls {
		// A shortfall can carry whatever a persona declared, nothing included,
		// and a gap in coverage is never shown without saying why.
		reason := strings.TrimSpace(shortfall.Reason)
		switch {
		case valueOf(shortfall.Claim) != "":
			others = append(others, fmt.Sprintf("A finding was set aside, as it cited code that was not read: “%s”", profile.inline(*shortfall.Claim)))
		case len(shortfall.Hunks) > 0:
			if reason == "" {
				reason = "it did not finish"
			}
			lens := valueOf(shortfall.Lens)
			at := slices.IndexFunc(gaps, func(g gap) bool { return g.reason == reason && g.lenses[0] == lens })
			if at < 0 {
				at = len(gaps)
				gaps = append(gaps, gap{reason: reason, lenses: []string{lens}})
			}
			for _, hunk := range shortfall.Hunks {
				if file := code(hunk.Path); !slices.Contains(gaps[at].files, file) {
					gaps[at].files = append(gaps[at].files, file)
				}
			}
		case reason == "":
			others = append(others, "Part of the review did not finish")
		default:
			others = append(others, profile.inline(capitalized(reason)))
		}
	}
	for _, gap := range together(gaps) {
		fmt.Fprintf(b, "- Not fully examined%s, as %s: %s\n", gap.kinds(profile), profile.inline(gap.reason), strings.Join(gap.files, ", "))
	}
	for _, other := range others {
		fmt.Fprintf(b, "- %s\n", other)
	}
	b.WriteString("\n")
}

type gap struct {
	reason string
	// One empty name when the gap belongs to no lens, as when the Scout made no plan.
	lenses []string
	files  []string
}

// Lenses that missed the same files for the same reason share a line.
func together(gaps []gap) []gap {
	var joined []gap
	for _, each := range gaps {
		at := slices.IndexFunc(joined, func(g gap) bool {
			return g.reason == each.reason && slices.Equal(g.files, each.files) && g.lenses[0] != "" && each.lenses[0] != ""
		})
		if at < 0 {
			joined = append(joined, each)
			continue
		}
		joined[at].lenses = append(joined[at].lenses, each.lenses...)
	}
	return joined
}

func (g gap) kinds(profile Profile) string {
	if g.lenses[0] == "" {
		return ""
	}
	var names []string
	for _, lens := range g.lenses {
		names = append(names, profile.inline(strings.ReplaceAll(lens, "_", " ")))
	}
	return " for " + listed(names)
}

func listed(names []string) string {
	last := len(names) - 1
	if last < 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:last], ", ") + " and " + names[last]
}

func capitalized(text string) string {
	first, size := utf8.DecodeRuneInString(text)
	return string(unicode.ToUpper(first)) + text[size:]
}

func listExcluded(b *strings.Builder, excluded []surfacev1.Exclusion, profile Profile) {
	if len(excluded) == 0 {
		return
	}
	b.WriteString("## Left out\n\n")
	var seen []string
	for _, exclusion := range excluded {
		if slices.Contains(seen, exclusion.Hunk.Path) {
			continue
		}
		seen = append(seen, exclusion.Hunk.Path)
		fmt.Fprintf(b, "- %s: %s\n", code(exclusion.Hunk.Path), profile.inline(exclusion.Reason))
	}
	var unmarked []string
	for _, exclusion := range excluded {
		if valueOf(exclusion.Unmarked) && !slices.Contains(unmarked, exclusion.Hunk.Path) {
			unmarked = append(unmarked, exclusion.Hunk.Path)
		}
	}
	switch len(unmarked) {
	case 0:
	case 1:
		b.WriteString("\n1 of these was left out by a rule alone, carrying no generated mark; tighten the `exclude` rule if it should be reviewed.\n")
	default:
		fmt.Fprintf(b, "\n%d of these were left out by a rule alone, carrying no generated mark; tighten the `exclude` rule if they should be reviewed.\n", len(unmarked))
	}
	b.WriteString("\n")
}

// A repository's owner learns here that a rule they wrote did not apply: the
// review shows it, so it is not left to a log nobody in CI reads.
func listNotApplied(b *strings.Builder, notApplied []surfacev1.RuleNotApplied, profile Profile) {
	if len(notApplied) == 0 {
		return
	}
	b.WriteString("## Rules not applied\n\n")
	// Files left out for one reason, such as guidance past what a review
	// follows, are said once, so the section stays a line per reason.
	var said []surfacev1.RuleNotApplied
	for i, rule := range notApplied {
		if slices.ContainsFunc(said, func(s surfacev1.RuleNotApplied) bool { return s.Rule == rule.Rule && s.Reason == rule.Reason }) {
			continue
		}
		said = append(said, rule)
		more := 0
		for j, other := range notApplied {
			if j != i && other.Rule == rule.Rule && other.Reason == rule.Reason {
				more++
			}
		}
		asks := code(rule.File) + " asks"
		if more > 0 {
			asks = fmt.Sprintf("%s and %d more ask", code(rule.File), more)
		}
		fmt.Fprintf(b, "- %s for %s: %s.\n", asks, code(rule.Rule), profile.inline(capitalized(rule.Reason)))
	}
	b.WriteString("\n")
}

func listUsage(b *strings.Builder, publication surfacev1.Publication, profile Profile) {
	cost, priced := 0.0, len(publication.Usage) > 0
	read, cached, written := 0, 0, 0
	for _, used := range publication.Usage {
		read += used.InputTokens + used.CacheWriteTokens + used.CachedTokens
		cached += used.CachedTokens
		written += used.OutputTokens
		if used.EstimatedCost == nil {
			priced = false
			continue
		}
		cost += *used.EstimatedCost
	}

	// Both times are optional on the wire: how long the review took is said
	// only when both came and agree, never made up from what is missing.
	b.WriteString("Reviewed")
	if head := profile.host.Reviewed; head != "" {
		b.WriteString(" ")
		b.WriteString(linked(short(head), profile.host.ReviewedAt))
	}
	if started, finished := publication.StartedAt, publication.FinishedAt; started != nil && finished != nil && !finished.Before(*started) {
		fmt.Fprintf(b, " in %s", duration(finished.Sub(*started)))
	}
	if read > 0 {
		fmt.Fprintf(b, ", reading %s tokens (%d%% from the cache) and writing %s", compact(read), cached*100/read, compact(written))
	}
	switch {
	case len(publication.Usage) == 0:
		b.WriteString(", with no model run.\n")
	case priced:
		fmt.Fprintf(b, ", at an estimated cost of %s.\n", money(cost, 2, valueOf(publication.Currency), profile))
	default:
		b.WriteString(", at a cost not known.\n")
	}
}

var closedAs = map[surfacev1.ClosedFindingCause]string{
	surfacev1.ClosedFindingCauseFixed:            "Fixed",
	surfacev1.ClosedFindingCauseWithdrawn:        "Withdrawn",
	surfacev1.ClosedFindingCauseAccepted:         "Accepted",
	surfacev1.ClosedFindingCauseResolvedByPerson: "Resolved by a person",
}

func causeOf(finding surfacev1.ClosedFinding, profile Profile) string {
	if said, known := closedAs[finding.Cause]; known {
		return said
	}
	return profile.inline(string(finding.Cause))
}

// Settled findings are counted and listed apart from the open ones, so none
// reads as still open, each said where it points as an open one is. Who
// closed one is text from the host, and its problem a model's, both shown as
// text.
func closedFindings(closed []surfacev1.ClosedFinding, othersTold bool, profile Profile) section {
	if len(closed) == 0 {
		return section{}
	}
	more := ""
	if othersTold {
		more = "more "
	}
	title := fmt.Sprintf("1 %searlier finding closed", more)
	if len(closed) > 1 {
		title = fmt.Sprintf("%d %searlier findings closed", len(closed), more)
	}
	var b strings.Builder
	for _, finding := range closed {
		said := causeOf(finding, profile)
		by := profile.inline(valueOf(finding.By))
		if by != "" && finding.Cause == surfacev1.ClosedFindingCauseResolvedByPerson {
			said = "Resolved"
		}
		if at := valueOf(finding.At); at != "" {
			said += ", at " + short(at)
		}
		if by != "" {
			said += ", by " + by
		}
		if profile.host.foundAgain(finding) {
			said += ", found again with its code unchanged"
		}
		fmt.Fprintf(&b, "- %s · %s: %s\n", Place(finding.Anchor), said, profile.inline(finding.Problem))
	}
	return section{title: title, body: strings.TrimSuffix(b.String(), "\n")}
}

type usageRow struct {
	sent                          [2]string
	persona                       string
	fresh, stored, reused, output int
	cost                          float64
	priced                        bool
	took                          time.Duration
}

// One row per persona: a lens's partitions are summed.
func usagePerPersona(usage []surfacev1.PersonaUsage, currency string, profile Profile) section {
	if len(usage) == 0 {
		return section{}
	}
	var rows []*usageRow
	for _, used := range usage {
		// Rows are told apart by what was sent, not by how it is shown: two
		// lenses whose escaped names read the same are still two.
		i := slices.IndexFunc(rows, func(row *usageRow) bool { return row.sent == sentAs(used) })
		if i < 0 {
			rows = append(rows, &usageRow{sent: sentAs(used), persona: personaOf(used, profile), priced: true})
			i = len(rows) - 1
		}
		row := rows[i]
		row.fresh += used.InputTokens
		row.stored += used.CacheWriteTokens
		row.reused += used.CachedTokens
		row.output += used.OutputTokens
		row.took += time.Duration(used.DurationMS) * time.Millisecond
		if used.EstimatedCost == nil {
			row.priced = false
		} else {
			row.cost += *used.EstimatedCost
		}
	}

	var b strings.Builder
	b.WriteString("| Persona | Fresh | Stored | Reused | Output | Cost | Total run time |\n|---|---:|---:|---:|---:|---:|---:|\n")
	for _, row := range rows {
		cost := "not known"
		if row.priced {
			cost = money(row.cost, 3, currency, profile)
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s |\n", row.persona,
			grouped(row.fresh), grouped(row.stored), grouped(row.reused), grouped(row.output), cost, duration(row.took))
	}
	b.WriteString("\nRuns overlap, so their total can be longer than the review took.")
	return section{title: "Usage per persona", body: b.String()}
}

func sentAs(used surfacev1.PersonaUsage) [2]string {
	return [2]string{used.Persona, valueOf(used.Lens)}
}

// A lens is free text on the wire, one a repository may add, so it is
// escaped like any other string the publication carries.
func personaOf(used surfacev1.PersonaUsage, profile Profile) string {
	if lens := valueOf(used.Lens); lens != "" {
		return profile.plain(lens)
	}
	return profile.plain(capitalized(used.Persona))
}

func money(amount float64, decimals int, currency string, profile Profile) string {
	number := strconv.FormatFloat(amount, 'f', decimals, 64)
	// Escaping adds characters, so the currency is measured as it was given.
	shown := profile.plain(currency)
	switch utf8.RuneCountInString(currency) {
	case 0:
		return number
	case 1:
		return shown + number
	default:
		return number + " " + shown
	}
}

// Rounded to the nearest thousand, and shown in millions from the first count
// that would round to 1000k.
func compact(tokens int) string {
	switch {
	case tokens >= 999_500:
		return fmt.Sprintf("%.2fM", float64(tokens)/1e6)
	case tokens >= 1_000:
		return fmt.Sprintf("%.0fk", float64(tokens)/1e3)
	}
	return fmt.Sprint(tokens)
}

func grouped(n int) string {
	digits := fmt.Sprint(n)
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return digits
}

func duration(d time.Duration) string {
	if d < 2*time.Minute {
		if seconds := fmt.Sprintf("%.0f", d.Seconds()); seconds != "1" {
			return seconds + " seconds"
		}
		return "1 second"
	}
	return fmt.Sprintf("%.1f minutes", d.Minutes())
}

// TODO: lay out each finding's citations and quotes, which the surface
// protocol's guide asks of an adapter.
func threadOf(finding surfacev1.Finding, profile Profile) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**%s**%s\n\n", severityOf(finding), tagged(labelsOf(finding)))
	fmt.Fprintf(&b, "**Problem.** %s\n\n**Impact.** %s\n\n**Remedy.** %s\n", profile.inline(finding.Substance.Problem),
		profile.inline(finding.Substance.Impact), profile.inline(finding.Substance.Remedy))
	proposal := strings.TrimRight(literal(valueOf(finding.Substance.Proposal)), "\n")
	switch {
	case strings.TrimSpace(proposal) == "":
	case !strings.Contains(proposal, "\n"):
		fmt.Fprintf(&b, "\n**Proposal.** %s\n", profile.inline(proposal))
	default:
		fence := fenceFor(proposal)
		fmt.Fprintf(&b, "\n%s\n%s\n%s\n", fence, proposal, fence)
	}
	if also := alsoRaisedOn(finding, profile); also != "" {
		fmt.Fprintf(&b, "\n%s\n", also)
	}
	return strings.TrimSpace(b.String())
}

// A merged finding sits where its lead points, so the other places it was
// raised on are named with it.
func alsoRaisedOn(finding surfacev1.Finding, profile Profile) string {
	named := []surfacev1.Anchor{finding.Anchor}
	var places []string
	for _, origin := range finding.MergedFrom {
		if slices.ContainsFunc(named, func(anchor surfacev1.Anchor) bool { return overlap(anchor, origin.Anchor) }) {
			continue
		}
		named = append(named, origin.Anchor)
		places = append(places, profile.linkedPlace(origin.Anchor, valueOf(origin.PlacedAt)))
	}
	if len(places) == 0 {
		return ""
	}
	return "**Also raised on** " + listed(places) + "."
}

func overlap(a, b surfacev1.Anchor) bool {
	if valueOf(a.Path) != valueOf(b.Path) {
		return false
	}
	if a.Kind != surfacev1.AnchorKindLines || b.Kind != surfacev1.AnchorKindLines {
		return true
	}
	return valueOf(a.StartLine) <= valueOf(b.EndLine) && valueOf(b.StartLine) <= valueOf(a.EndLine)
}

// The fence is longer than any run of backticks inside the proposal, or the
// proposal could end the block early.
func fenceFor(proposal string) string {
	return strings.Repeat("`", max(3, longestRun(proposal, '`')+1))
}
