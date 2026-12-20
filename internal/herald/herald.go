package herald

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/one-harsh/panel/internal/gate"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/surface"
)

type Herald struct {
	surface surface.Surface
	trailer string
	logger  *logging.Logger
}

func New(s surface.Surface, trailer string, logger *logging.Logger) *Herald {
	return &Herald{surface: s, trailer: trailer, logger: logger}
}

func (h *Herald) Publish(ctx context.Context, artifact review.Artifact) error {
	// TODO: ask the surface whether the change still stands before writing,
	// once a surface publishes for a change that can move under a review.
	publication := compose(artifact)
	publication.Trailer = h.trailer
	if err := h.surface.Publish(ctx, publication); err != nil {
		return fmt.Errorf("herald: %w", err)
	}
	h.logger.WithContext(ctx).Info("review published", logging.Outcome(artifact.Verdict.Outcome))
	return nil
}

var outcomes = map[review.Outcome]string{
	review.OutcomeBlocked:                  "Blocked",
	review.OutcomeNeedsPerson:              "Needs a person",
	review.OutcomeIncomplete:               "Incomplete",
	review.OutcomeApprovableWithAdvisories: "Approvable, with advisories",
	review.OutcomeApprovableClean:          "Approvable",
}

// Everything shown is rendered from the artifact, for the people reading the
// review rather than as a copy of it: identifiers and every lens's own wording
// of a merged finding stay in the artifact. The summary
// accounts for every finding but never holds the only copy of one: each also
// has its thread.
// What Panel reads is data, so every word a model or a file wrote is shown as
// text and can never become the report's own structure, such as a verdict.
func compose(artifact review.Artifact) surface.Publication {
	findings := slices.Clone(artifact.Findings)
	slices.SortStableFunc(findings, func(a, b review.Finding) int {
		return rank(a.Severity) - rank(b.Severity)
	})

	var b strings.Builder
	verdict(&b, artifact.Verdict, artifact.Risks)
	if artifact.Summary != "" {
		fmt.Fprintf(&b, "%s\n\n", surface.Inline(artifact.Summary))
	}
	listFindings(&b, findings)
	listRisks(&b, artifact.Risks)
	listShortfalls(&b, artifact.Coverage.Shortfalls)
	listExcluded(&b, artifact.Plan.Excluded)
	listNotApplied(&b, artifact.RulesNotApplied)
	listUsage(&b, artifact)

	publication := surface.Publication{Summary: strings.TrimSpace(b.String()), Details: usagePerPersona(artifact.Usage, artifact.Currency)}
	for _, finding := range findings {
		publication.Threads = append(publication.Threads, surface.Thread{Finding: finding.ID, Severity: finding.Severity, Anchor: finding.Anchor, Body: thread(finding)})
	}
	return publication
}

func rank(severity review.Severity) int {
	if severity == review.SeverityBlocking {
		return 0
	}
	return 1
}

func verdict(b *strings.Builder, v review.Verdict, risks []review.RiskFlag) {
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
		if gate.Blocks(risk) {
			fmt.Fprintf(b, "**Blocked by Panel's rules:** %s.\n\n", surface.Inline(risk.Reason))
		}
	}
}

// A lens is named to the reader only where it changes how they act on a
// finding, as a security finding is triaged apart from the rest; which lens
// raised any other is Panel's own concern, kept in the artifact.
var shown = map[review.Lens]string{
	review.LensSecurity: "Security",
}

// A merged finding takes the label of every lens that raised it, so security
// is named even when another lens wrote the merge.
func labelsOf(finding review.Finding) string {
	lenses := []review.Lens{finding.Lens}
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
func severityOf(finding review.Finding) string {
	if finding.Severity == review.SeverityBlocking {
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

// A reader looking for what blocks is not made to read every place: an
// advisory finding is counted, since its thread says the rest, and named only
// when it is triaged apart, as security is.
func listFindings(b *strings.Builder, findings []review.Finding) {
	b.WriteString("## Findings\n\n")
	if len(findings) == 0 {
		b.WriteString("No findings.\n\n")
		return
	}
	advisories := 0
	var files []string
	wholeChange := false
	for _, finding := range findings {
		if finding.Severity == review.SeverityBlocking {
			fmt.Fprintf(b, "- **Blocking**%s · %s: %s\n", tagged(labelsOf(finding)),
				surface.Code(surface.Place(finding.Anchor)), surface.Inline(finding.Substance.Problem))
			continue
		}
		advisories++
		switch {
		case labelsOf(finding) == "":
		case finding.Anchor.Path == "":
			wholeChange = true
		case !slices.Contains(files, surface.Code(finding.Anchor.Path)):
			files = append(files, surface.Code(finding.Anchor.Path))
		}
	}
	if advisories == 0 {
		b.WriteString("\n")
		return
	}
	if advisories < len(findings) {
		b.WriteString("\n")
	}
	if advisories == 1 {
		b.WriteString("1 advisory finding, in its own thread.")
	} else {
		fmt.Fprintf(b, "%d advisory findings, each in its own thread.", advisories)
	}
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

func listRisks(b *strings.Builder, risks []review.RiskFlag) {
	risks = slices.DeleteFunc(slices.Clone(risks), gate.Blocks)
	if len(risks) == 0 {
		return
	}
	b.WriteString("## Risks\n\n")
	// Who raised a risk matters to some readers, so it is said, but after it.
	for _, risk := range risks {
		from := "the Scout"
		if risk.Source == review.RiskFromRules {
			from = "Panel's rules"
		}
		fmt.Fprintf(b, "- %s *— raised by %s*\n", surface.Inline(risk.Reason), from)
	}
	b.WriteString("\n")
}

// Said as what was not examined rather than which persona fell short: a
// reader needs to know where problems could still be.
func listShortfalls(b *strings.Builder, shortfalls []review.Shortfall) {
	b.WriteString("## Coverage\n\n")
	if len(shortfalls) == 0 {
		b.WriteString("Every planned examination finished.\n\n")
		return
	}
	var reasons, others []string
	files := map[string][]string{}
	for _, shortfall := range shortfalls {
		// A shortfall can carry whatever a persona declared, nothing included,
		// and a gap in coverage is never shown without saying why.
		reason := strings.TrimSpace(shortfall.Reason)
		switch {
		case shortfall.Claim != "":
			others = append(others, fmt.Sprintf("A finding was set aside, as it cited code that was not read: “%s”", surface.Inline(shortfall.Claim)))
		case len(shortfall.Hunks) > 0:
			if reason == "" {
				reason = "it did not finish"
			}
			if !slices.Contains(reasons, reason) {
				reasons = append(reasons, reason)
			}
			for _, hunk := range shortfall.Hunks {
				if file := surface.Code(hunk.Path); !slices.Contains(files[reason], file) {
					files[reason] = append(files[reason], file)
				}
			}
		case reason == "":
			others = append(others, "Part of the review did not finish")
		default:
			others = append(others, surface.Inline(capitalized(reason)))
		}
	}
	for _, reason := range reasons {
		fmt.Fprintf(b, "- Not fully examined, as %s: %s\n", surface.Inline(reason), strings.Join(files[reason], ", "))
	}
	for _, other := range others {
		fmt.Fprintf(b, "- %s\n", other)
	}
	b.WriteString("\n")
}

func capitalized(text string) string {
	first, size := utf8.DecodeRuneInString(text)
	return string(unicode.ToUpper(first)) + text[size:]
}

func listExcluded(b *strings.Builder, excluded []review.Exclusion) {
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
		fmt.Fprintf(b, "- %s: %s\n", surface.Code(exclusion.Hunk.Path), surface.Inline(exclusion.Reason))
	}
	var unmarked []string
	for _, exclusion := range excluded {
		if exclusion.Unmarked && !slices.Contains(unmarked, exclusion.Hunk.Path) {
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
func listNotApplied(b *strings.Builder, notApplied []review.RuleNotApplied) {
	if len(notApplied) == 0 {
		return
	}
	b.WriteString("## Rules not applied\n\n")
	// Files left out for one reason, such as guidance past what a review
	// follows, are said once, so the section stays a line per reason.
	var said []review.RuleNotApplied
	for i, rule := range notApplied {
		if slices.ContainsFunc(said, func(s review.RuleNotApplied) bool { return s.Rule == rule.Rule && s.Reason == rule.Reason }) {
			continue
		}
		said = append(said, rule)
		more := 0
		for j, other := range notApplied {
			if j != i && other.Rule == rule.Rule && other.Reason == rule.Reason {
				more++
			}
		}
		asks := surface.Code(rule.File) + " asks"
		if more > 0 {
			asks = fmt.Sprintf("%s and %d more ask", surface.Code(rule.File), more)
		}
		fmt.Fprintf(b, "- %s for %s: %s.\n", asks, surface.Code(rule.Rule), surface.Inline(capitalized(rule.Reason)))
	}
	b.WriteString("\n")
}

func listUsage(b *strings.Builder, artifact review.Artifact) {
	cost, priced := 0.0, len(artifact.Usage) > 0
	read, cached, written := 0, 0, 0
	for _, used := range artifact.Usage {
		read += used.InputTokens + used.CacheWriteTokens + used.CachedTokens
		cached += used.CachedTokens
		written += used.OutputTokens
		if used.EstimatedCost == nil {
			priced = false
			continue
		}
		cost += *used.EstimatedCost
	}

	fmt.Fprintf(b, "Reviewed in %s", duration(artifact.FinishedAt.Sub(artifact.StartedAt)))
	if read > 0 {
		fmt.Fprintf(b, ", reading %s tokens (%d%% from the cache) and writing %s", compact(read), cached*100/read, compact(written))
	}
	if priced {
		fmt.Fprintf(b, ", at an estimated cost of %s.\n", money(cost, 2, artifact.Currency))
	} else {
		b.WriteString(", at a cost not known.\n")
	}
}

type usageRow struct {
	persona                       string
	fresh, stored, reused, output int
	cost                          float64
	priced                        bool
	took                          time.Duration
}

// One row per persona: a lens's partitions are summed.
func usagePerPersona(usage []review.PersonaUsage, currency string) surface.Section {
	if len(usage) == 0 {
		return surface.Section{}
	}
	var rows []*usageRow
	for _, used := range usage {
		i := slices.IndexFunc(rows, func(row *usageRow) bool { return row.persona == personaOf(used) })
		if i < 0 {
			rows = append(rows, &usageRow{persona: personaOf(used), priced: true})
			i = len(rows) - 1
		}
		row := rows[i]
		row.fresh += used.InputTokens
		row.stored += used.CacheWriteTokens
		row.reused += used.CachedTokens
		row.output += used.OutputTokens
		row.took += time.Duration(used.DurationMillis) * time.Millisecond
		if used.EstimatedCost == nil {
			row.priced = false
		} else {
			row.cost += *used.EstimatedCost
		}
	}

	var b strings.Builder
	b.WriteString("| Persona | Fresh | Stored | Reused | Output | Cost | Time |\n|---|---:|---:|---:|---:|---:|---:|\n")
	for _, row := range rows {
		cost := "not known"
		if row.priced {
			cost = money(row.cost, 3, currency)
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s |\n", row.persona,
			grouped(row.fresh), grouped(row.stored), grouped(row.reused), grouped(row.output), cost, duration(row.took))
	}
	return surface.Section{Title: "Usage per persona", Body: strings.TrimSuffix(b.String(), "\n")}
}

func personaOf(used review.PersonaUsage) string {
	if used.Lens != "" {
		return string(used.Lens)
	}
	return capitalized(used.Persona)
}

func money(amount float64, decimals int, currency string) string {
	number := strconv.FormatFloat(amount, 'f', decimals, 64)
	switch utf8.RuneCountInString(currency) {
	case 0:
		return number
	case 1:
		return currency + number
	default:
		return number + " " + currency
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

func thread(finding review.Finding) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**%s**%s\n\n", severityOf(finding), tagged(labelsOf(finding)))
	fmt.Fprintf(&b, "**Problem.** %s\n\n**Impact.** %s\n\n**Remedy.** %s\n", surface.Inline(finding.Substance.Problem),
		surface.Inline(finding.Substance.Impact), surface.Inline(finding.Substance.Remedy))
	if proposal := strings.TrimRight(surface.Literal(finding.Substance.Proposal), "\n"); proposal != "" {
		fence := fenceFor(proposal)
		fmt.Fprintf(&b, "\n%s\n%s\n%s\n", fence, proposal, fence)
	}
	return strings.TrimSpace(b.String())
}

// A proposal is code a model wrote, so its fence is longer than any run of
// backticks inside it, or the code could end the block early.
func fenceFor(code string) string {
	longest, run := 0, 0
	for _, r := range code {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return strings.Repeat("`", max(3, longest+1))
}
