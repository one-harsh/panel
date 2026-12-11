package herald

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/surface"
)

type Herald struct {
	surface surface.Surface
	logger  *logging.Logger
}

func New(s surface.Surface, logger *logging.Logger) *Herald {
	return &Herald{surface: s, logger: logger}
}

func (h *Herald) Publish(ctx context.Context, artifact review.Artifact) error {
	// TODO: ask the surface whether the change still stands before writing,
	// once a surface publishes for a change that can move under a review.
	if err := h.surface.Publish(ctx, compose(artifact)); err != nil {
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

// Everything shown is rendered from the artifact, and the summary lists every
// finding but never holds the only copy of one: each also has its thread.
// What Panel reads is data, so every word a model or a file wrote is shown as
// text and can never become the report's own structure, such as a verdict.
func compose(artifact review.Artifact) surface.Publication {
	findings := slices.Clone(artifact.Findings)
	slices.SortStableFunc(findings, func(a, b review.Finding) int {
		return rank(a.Severity) - rank(b.Severity)
	})

	var b strings.Builder
	verdict(&b, artifact.Verdict)
	if artifact.Summary != "" {
		fmt.Fprintf(&b, "%s\n\n", surface.Inline(artifact.Summary))
	}
	listFindings(&b, findings)
	listRisks(&b, artifact.Risks)
	listShortfalls(&b, artifact.Coverage.Shortfalls)
	listExcluded(&b, artifact.Plan.Excluded)
	listUsage(&b, artifact)

	publication := surface.Publication{Summary: strings.TrimSpace(b.String())}
	for _, finding := range findings {
		publication.Threads = append(publication.Threads, surface.Thread{Finding: finding.ID, Anchor: finding.Anchor, Body: thread(finding)})
	}
	return publication
}

func rank(severity review.Severity) int {
	if severity == review.SeverityBlocking {
		return 0
	}
	return 1
}

func verdict(b *strings.Builder, v review.Verdict) {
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
}

// A merge is said to come from every lens that raised it, since each re-checks
// its own part.
func lensesOf(finding review.Finding) string {
	lenses := []string{string(finding.Lens)}
	for _, origin := range finding.MergedFrom {
		if !slices.Contains(lenses, string(origin.Lens)) {
			lenses = append(lenses, string(origin.Lens))
		}
	}
	return strings.Join(lenses, ", ")
}

func listFindings(b *strings.Builder, findings []review.Finding) {
	b.WriteString("## Findings\n\n")
	if len(findings) == 0 {
		b.WriteString("No findings.\n\n")
		return
	}
	for _, finding := range findings {
		fmt.Fprintf(b, "- **%s** · %s · %s · %s: %s\n", finding.ID, finding.Severity, lensesOf(finding),
			surface.Code(surface.Place(finding.Anchor)), surface.Inline(finding.Substance.Problem))
	}
	b.WriteString("\n")
}

func listRisks(b *strings.Builder, risks []review.RiskFlag) {
	if len(risks) == 0 {
		return
	}
	b.WriteString("## Risks\n\n")
	for _, risk := range risks {
		from := "the Scout"
		if risk.Source == review.RiskFromRules {
			from = "the rules"
		}
		fmt.Fprintf(b, "- %s (from %s)\n", surface.Inline(risk.Reason), from)
	}
	b.WriteString("\n")
}

func listShortfalls(b *strings.Builder, shortfalls []review.Shortfall) {
	b.WriteString("## Coverage\n\n")
	if len(shortfalls) == 0 {
		b.WriteString("Every planned examination finished.\n\n")
		return
	}
	for _, shortfall := range shortfalls {
		where := "The review"
		switch {
		case shortfall.Lens != "":
			where = fmt.Sprintf("%s on %s", shortfall.Lens, shortfall.Partition)
		case shortfall.Partition != "":
			where = string(shortfall.Partition)
		}
		fmt.Fprintf(b, "- %s: %s", where, surface.Inline(shortfall.Reason))
		if shortfall.Claim != "" {
			fmt.Fprintf(b, ": “%s”", surface.Inline(shortfall.Claim))
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")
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
	b.WriteString("\n")
}

func listUsage(b *strings.Builder, artifact review.Artifact) {
	b.WriteString("## Usage\n\n")
	b.WriteString("| Persona | Fresh | Stored | Reused | Output | Cost | Time |\n|---|---|---|---|---|---|---|\n")
	var total review.PersonaUsage
	var cost float64
	priced := len(artifact.Usage) > 0
	for _, used := range artifact.Usage {
		fmt.Fprintf(b, "| %s | %d | %d | %d | %d | %s | %s |\n", who(used), used.InputTokens, used.CacheWriteTokens,
			used.CachedTokens, used.OutputTokens, costOf(used.EstimatedCost), seconds(time.Duration(used.DurationMillis)*time.Millisecond))
		total.InputTokens += used.InputTokens
		total.CacheWriteTokens += used.CacheWriteTokens
		total.CachedTokens += used.CachedTokens
		total.OutputTokens += used.OutputTokens
		if used.EstimatedCost == nil {
			priced = false
		} else {
			cost += *used.EstimatedCost
		}
	}
	totalCost := "unknown"
	if priced {
		totalCost = fmt.Sprintf("%.4f", cost)
	}
	fmt.Fprintf(b, "| **All** | %d | %d | %d | %d | %s | %s |\n", total.InputTokens, total.CacheWriteTokens,
		total.CachedTokens, total.OutputTokens, totalCost, seconds(artifact.FinishedAt.Sub(artifact.StartedAt)))
}

func who(used review.PersonaUsage) string {
	if used.Lens == "" {
		return used.Persona
	}
	return fmt.Sprintf("%s, %s on %s", used.Persona, used.Lens, used.Partition)
}

func costOf(cost *float64) string {
	if cost == nil {
		return "unknown"
	}
	return fmt.Sprintf("%.4f", *cost)
}

func seconds(d time.Duration) string {
	return fmt.Sprintf("%.1f s", d.Seconds())
}

func thread(finding review.Finding) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**%s** · %s · %s\n\n", finding.ID, finding.Severity, lensesOf(finding))
	fmt.Fprintf(&b, "**Problem.** %s\n\n**Impact.** %s\n\n**Remedy.** %s\n", surface.Inline(finding.Substance.Problem),
		surface.Inline(finding.Substance.Impact), surface.Inline(finding.Substance.Remedy))
	if proposal := strings.TrimRight(surface.Literal(finding.Substance.Proposal), "\n"); proposal != "" {
		fence := fenceFor(proposal)
		fmt.Fprintf(&b, "\n%s\n%s\n%s\n", fence, proposal, fence)
	}
	for _, origin := range finding.MergedFrom {
		if origin.ID == finding.ID {
			continue
		}
		fmt.Fprintf(&b, "\n**Also from %s** (%s, %s). %s %s\n", origin.Lens, origin.ID, origin.Severity,
			surface.Inline(origin.Substance.Problem), surface.Inline(origin.Substance.Impact))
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
