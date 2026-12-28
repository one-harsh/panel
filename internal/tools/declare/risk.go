package declare

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

type effectKind string

const (
	deletesForGood     effectKind = "deletes_for_good"
	takesAway          effectKind = "takes_away"
	allows             effectKind = "allows"
	cannotBeCalledBack effectKind = "cannot_be_called_back"
)

var effectKinds = []effectKind{deletesForGood, takesAway, allows, cannotBeCalledBack}

// Every fact is a citation, never a yes or no, so Panel can check that the
// lines exist.
type effect struct {
	Does           string           `json:"does"`
	Kind           effectKind       `json:"kind"`
	Citations      []review.CodeRef `json:"citations"`
	CopyKept       *review.CodeRef  `json:"copy_kept,omitempty"`
	Reachable      *review.CodeRef  `json:"reachable,omitempty"`
	ReliedOn       *review.CodeRef  `json:"relied_on,omitempty"`
	AlreadyDecided *quotation       `json:"already_decided,omitempty"`
	Earlier        review.RiskID    `json:"earlier,omitempty"`

	// Read from the diff, never from the Scout: whether the citations reach
	// lines the change removes or edits, and lines a risk may be raised from.
	removes, anew bool
}

type quotation struct {
	review.CodeRef
	Quote string `json:"quote"`
}

type fact struct {
	name  string
	cited *review.CodeRef
	kinds []effectKind
	quote *string
}

func (e effect) facts() []fact {
	facts := slices.DeleteFunc([]fact{
		{name: "copy_kept", cited: e.CopyKept, kinds: []effectKind{deletesForGood}},
		{name: "reachable", cited: e.Reachable, kinds: []effectKind{deletesForGood}},
		{name: "relied_on", cited: e.ReliedOn, kinds: []effectKind{takesAway}},
	}, func(f fact) bool { return f.cited == nil })
	if e.AlreadyDecided != nil {
		facts = append(facts, fact{"already_decided", &e.AlreadyDecided.CodeRef, effectKinds, &e.AlreadyDecided.Quote})
	}
	return facts
}

type ruling struct {
	risk     bool
	rule     string
	question string
}

// Rules decide the verdict: the Scout reports what the change does, and only
// this function makes it a risk.
func ruleOn(e effect, reported []effect) ruling {
	switch {
	case e.AlreadyDecided != nil:
		return ruling{rule: "already_decided", question: fmt.Sprintf("Does the change stay within what %s decides?", describe([]review.CodeRef{e.AlreadyDecided.CodeRef}))}
	// A copy kept inside the project is no use to those the same change takes
	// something away from.
	case e.Kind == deletesForGood && e.CopyKept != nil && e.Reachable == nil && !slices.ContainsFunc(reported, takesSomethingAway):
		return ruling{rule: "copy_kept", question: fmt.Sprintf("Does the copy at %s keep everything this deletes?", describe([]review.CodeRef{*e.CopyKept}))}
	case e.Kind == takesAway && (!e.removes || e.ReliedOn == nil):
		return ruling{rule: "not_relied_on", question: "Does anything still rely on what this takes away or changes?"}
	}
	return ruling{risk: true, rule: string(e.Kind)}
}

func takesSomethingAway(e effect) bool {
	return e.Kind == takesAway && e.removes && e.AlreadyDecided == nil
}

func factSchema(description string, quoted bool) string {
	at, required := `"enum":["head","merge_base","base"],"description":"The side the lines are on; the head when left out."`, `"path","start_line","end_line"`
	quote := ""
	if quoted {
		at, required = `"enum":["merge_base"]`, required+`,"at","quote"`
		quote = `,"quote":{"type":"string","description":"The words in those lines that say so."}`
	}
	return `{"type":"object","description":"` + description + `","properties":{` +
		`"path":{"type":"string"},"start_line":{"type":"integer","minimum":1},"end_line":{"type":"integer","minimum":1},` +
		`"at":{"type":"string",` + at + `}` + quote + `},"required":[` + required + `],"additionalProperties":false}`
}

func risksSchema(judgedAgain bool) string {
	earlier := ""
	if judgedAgain {
		earlier = `,"earlier":{"type":"string","description":"The id of the risk your assignment gives to judge again, when this is that risk. Left out otherwise."}`
	}
	return `{"type":"array","description":"What the change does that may need a person's approval, with the facts its kind asks for; an empty list when there is nothing. Panel's rules decide which is a risk.","items":{"type":"object","properties":{` +
		`"does":{"type":"string","description":"What the change does, and to what, in one short sentence."},` +
		`"kind":{"type":"string","enum":["deletes_for_good","takes_away","allows","cannot_be_called_back"]},` +
		`"citations":{"type":"array","items":` + citationSchema + `,"description":"The changed lines it concerns, at least one: at the head, or at merge_base for what the change removes."},` +
		`"copy_kept":` + factSchema("For deletes_for_good: where everything deleted is also kept.", false) + `,` +
		`"reachable":` + factSchema("For deletes_for_good: where people outside the project could reach what is deleted.", false) + `,` +
		`"relied_on":` + factSchema("For takes_away: where the repository promises this very thing to those who use it, or names who outside it relies on it.", false) + `,` +
		`"already_decided":` + factSchema("For any kind: where a document already decided this very thing, in lines this change leaves alone.", true) + earlier + `},` +
		`"required":["does","kind","citations"],"additionalProperties":false}}`
}

// A fact's citation is replaced by the lines found, so a ruling's question
// points at lines that exist.
func (p *Planning) checkEffect(ctx context.Context, where string, e *effect, unchanged map[string]bool, fail func(string, ...any)) {
	if strings.TrimSpace(e.Does) == "" {
		fail("%s does not say what the change does", where)
	}
	p.checkCitations(where, e, unchanged, fail)
	if e.Earlier != "" && !slices.ContainsFunc(p.scoping.JudgedAgain, func(risk review.RiskFlag) bool { return risk.ID == e.Earlier }) {
		fail("%s names %q as earlier, which is not a risk to judge again: leave it out", where, e.Earlier)
	}
	if !slices.Contains(effectKinds, e.Kind) {
		fail("%s: kind must be deletes_for_good, takes_away, allows or cannot_be_called_back, not %q", where, e.Kind)
		return
	}
	for _, f := range e.facts() {
		if !slices.Contains(f.kinds, e.Kind) {
			fail("%s gives %s, which is not a fact of %s: leave it out", where, f.name, e.Kind)
			continue
		}
		if f.quote != nil && f.cited.At != review.SideMergeBase {
			fail("%s: %s is cited at the merge base only: give lines there, with at merge_base", where, f.name)
			continue
		}
		found, err := p.locate(ctx, *f.cited)
		if err != nil {
			fail("%s: %s %s", where, f.name, err)
			continue
		}
		*f.cited = found
		if f.quote != nil {
			if err := p.says(ctx, found, *f.quote); err != nil {
				fail("%s: %s %s", where, f.name, err)
			}
		}
	}
}

func (p *Planning) checkCitations(where string, e *effect, unchanged map[string]bool, fail func(string, ...any)) {
	if len(e.Citations) == 0 {
		fail("%s cites no lines", where)
		return
	}
	if err := validCitations(e.Citations); err != nil {
		fail("%s: %s", where, err)
		return
	}
	normalize(e.Citations)
	for _, citation := range e.Citations {
		reached := false
		for number, within := range p.hunks {
			cited := tools.Cited(citation, within)
			if len(cited) == 0 {
				continue
			}
			reached = true
			e.removes = e.removes || slices.ContainsFunc(cited, hasOldLines)
			e.anew = e.anew || !unchanged[number] ||
				slices.ContainsFunc(p.scoping.JudgedAgain, func(again review.RiskFlag) bool {
					return slices.ContainsFunc(again.Citations, func(ref review.CodeRef) bool { return len(tools.Cited(ref, within)) > 0 })
				})
		}
		if !reached {
			fail("%s cites %s, which is not among the changed lines under review: cite lines the change adds or edits, or at merge_base, lines it removes",
				where, describe([]review.CodeRef{citation}))
		}
	}
}

// Models leave a document's emphasis out when they copy its words.
var emphasis = strings.NewReplacer("*", "", "`", "")

func (p *Planning) says(ctx context.Context, ref review.CodeRef, quote string) error {
	side, revision, err := p.trees.Resolve(ref.At)
	if err != nil {
		return err
	}
	lines, err := tools.ReadLines(ctx, p.reader, revision, side, ref.Path)
	if err != nil {
		return err
	}
	plain := func(text string) string { return comparable(emphasis.Replace(text)) }
	if words := plain(quote); words == "" || !strings.Contains(plain(strings.Join(lines[ref.StartLine-1:ref.EndLine], "\n")), words) {
		return fmt.Errorf("quotes words that %s does not hold: copy the words that say it, or leave it out", describe([]review.CodeRef{ref}))
	}
	return nil
}

// Code and a migration say what was done, not what was decided.
var documents = []string{".md", ".mdx", ".markdown", ".rst", ".adoc", ".txt"}

// A change cannot rewrite the rules it is reviewed under. The quote is read at
// the merge base, so the change did not write it. A decision whose lines the
// change edits is being changed, so it does not count.
func (p *Planning) decides(ref review.CodeRef) bool {
	hunks := slices.Concat(slices.Collect(maps.Values(p.hunks))...)
	for _, exclusion := range p.excluded {
		hunks = append(hunks, exclusion.Hunk)
	}
	return slices.Contains(documents, strings.ToLower(filepath.Ext(ref.Path))) && !slices.ContainsFunc(tools.Cited(ref, hunks), hasOldLines)
}

func hasOldLines(hunk review.Hunk) bool { return hunk.OldLines > 0 }

// Nothing is silently lost: an effect the rules do not count as a risk is
// asked of the Specialists, and a risk on lines unchanged since the earlier
// review is given back by its index.
func (p *Planning) applyRules(ctx context.Context, effects []effect, partitions []review.Partition) (risks []review.RiskFlag, notTaken []int) {
	log := p.logger.WithContext(ctx)
	for i, e := range effects {
		if e.AlreadyDecided != nil && !p.decides(e.AlreadyDecided.CodeRef) {
			log.Info("a decision is not counted: the change edits the lines quoted, or they are not in a document", logging.Reason(strings.TrimSpace(e.Does)))
			effects[i].AlreadyDecided = nil
		}
	}
	for i, e := range effects {
		does := strings.TrimSpace(e.Does)
		ruled := ruleOn(e, effects)
		// A risk named as an earlier one is the Scout's judgment of that risk
		// again, so it is taken wherever it is cited.
		if ruled.risk && e.Earlier == "" && (!e.anew || p.stands(e)) {
			notTaken = append(notTaken, i)
			continue
		}
		if ruled.risk {
			log.Info("the rules make a reported effect a risk", logging.Rule(ruled.rule), logging.Reason(does))
			risks = append(risks, review.RiskFlag{ID: e.Earlier, Source: review.RiskFromScout, Reason: does, Citations: e.Citations})
			continue
		}
		asked := &partitions[holding(partitions, e.Citations)]
		log.Info("the rules make a reported effect a question, not a risk", logging.Rule(ruled.rule), logging.Reason(does), logging.Partition(asked.ID))
		asked.Assessment.Questions = append(asked.Assessment.Questions, strings.TrimSuffix(does, ".")+" (at "+describe(e.Citations)+"). "+ruled.question)
	}
	return risks, notTaken
}

// A risk reported only on lines where one already stands is that risk again.
func (p *Planning) stands(e effect) bool {
	return e.Earlier == "" && !slices.ContainsFunc(e.Citations, func(cited review.CodeRef) bool {
		return !slices.ContainsFunc(p.scoping.Standing, func(ref review.CodeRef) bool {
			return ref.Path == cited.Path && ref.At == cited.At && ref.StartLine <= cited.EndLine && cited.StartLine <= ref.EndLine
		})
	})
}

func holding(partitions []review.Partition, citations []review.CodeRef) int {
	for _, ref := range citations {
		at := slices.IndexFunc(partitions, func(partition review.Partition) bool { return len(tools.Cited(ref, partition.Hunks)) > 0 })
		if at >= 0 {
			return at
		}
	}
	return 0
}
