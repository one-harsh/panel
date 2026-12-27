package declare

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules"
)

func lines(path string, start, end int, at review.Side) *review.CodeRef {
	return &review.CodeRef{Path: path, StartLine: start, EndLine: end, At: at}
}

func TestRuleOn_OnlyTheFactsOfAnEffectMakeItARisk(t *testing.T) {
	cited := lines("a.md", 2, 3, review.SideMergeBase)
	const (
		within  = "Does the change stay within what a.md lines 2–3 at the merge base decides?"
		copied  = "Does the copy at a.md lines 2–3 at the merge base keep everything this deletes?"
		reliant = "Does anything still rely on what this takes away or changes?"
	)
	for name, tc := range map[string]struct {
		effect effect
		want   ruling
	}{
		"deleted, nothing cited":                 {effect{Kind: deletesForGood}, ruling{risk: true, rule: "deletes_for_good"}},
		"deleted, a copy kept":                   {effect{Kind: deletesForGood, CopyKept: cited}, ruling{rule: "copy_kept", question: copied}},
		"deleted, a copy kept but reachable":     {effect{Kind: deletesForGood, CopyKept: cited, Reachable: cited}, ruling{risk: true, rule: "deletes_for_good"}},
		"deleted, already decided":               {effect{Kind: deletesForGood, Reachable: cited, AlreadyDecided: &quotation{CodeRef: *cited}}, ruling{rule: "already_decided", question: within}},
		"taken away, nobody named":               {effect{Kind: takesAway, removes: true}, ruling{rule: "not_relied_on", question: reliant}},
		"taken away, only lines added cited":     {effect{Kind: takesAway, ReliedOn: cited}, ruling{rule: "not_relied_on", question: reliant}},
		"taken away from someone named":          {effect{Kind: takesAway, removes: true, ReliedOn: cited}, ruling{risk: true, rule: "takes_away"}},
		"taken away, already decided":            {effect{Kind: takesAway, removes: true, ReliedOn: cited, AlreadyDecided: &quotation{CodeRef: *cited}}, ruling{rule: "already_decided", question: within}},
		"allowed":                                {effect{Kind: allows}, ruling{risk: true, rule: "allows"}},
		"allowed, already decided":               {effect{Kind: allows, AlreadyDecided: &quotation{CodeRef: *cited}}, ruling{rule: "already_decided", question: within}},
		"cannot be called back":                  {effect{Kind: cannotBeCalledBack}, ruling{risk: true, rule: "cannot_be_called_back"}},
		"cannot be called back, already decided": {effect{Kind: cannotBeCalledBack, AlreadyDecided: &quotation{CodeRef: *cited}}, ruling{rule: "already_decided", question: within}},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, ruleOn(tc.effect, []effect{tc.effect}))
		})
	}
}

// A field of an API removed with the data behind it: a copy the project keeps
// does not serve those who read the field.
func TestRuleOn_DeletingWhatIsAlsoTakenAwayIsARiskThoughACopyIsKept(t *testing.T) {
	cited := lines("a.md", 2, 3, review.SideMergeBase)
	deleted := effect{Kind: deletesForGood, CopyKept: cited}
	for name, tc := range map[string]struct {
		alongside effect
		risk      bool
	}{
		"a field is taken away":            {effect{Kind: takesAway, removes: true}, true},
		"only lines added are cited":       {effect{Kind: takesAway}, false},
		"taking it away was decided":       {effect{Kind: takesAway, removes: true, AlreadyDecided: &quotation{CodeRef: *cited}}, false},
		"something else is reported of it": {effect{Kind: allows}, false},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.risk, ruleOn(deleted, []effect{deleted, tc.alongside}).risk)
		})
	}
}

func TestSubmitPlan_ADecisionCountsUnlessTheChangeEditsTheLinesQuoted(t *testing.T) {
	editing := func(line int) review.Hunk {
		return review.Hunk{Path: "docs/x.md", OldPath: "docs/old.md", OldStart: line, OldLines: 1, NewStart: line, NewLines: 1}
	}
	for name, tc := range map[string]struct {
		first    review.Hunk
		excluded review.Hunk
		path     string
		risk     bool
	}{
		"a document left alone":                   {editX, trusted.Hunk, "docs/old.md", false},
		"other lines of it edited":                {editing(2), trusted.Hunk, "docs/old.md", false},
		"a line added beside them":                {review.Hunk{Path: "docs/old.md", OldStart: 1, NewStart: 2, NewLines: 1}, trusted.Hunk, "docs/old.md", false},
		"the lines quoted edited":                 {editing(1), trusted.Hunk, "docs/old.md", true},
		"the same, in a file the rules leave out": {editX, editing(1), "docs/old.md", true},
		"code": {editX, trusted.Hunk, "a.sql", true},
	} {
		t.Run(name, func(t *testing.T) {
			planning, reader := newPlanningOf(t, rules.Rules{Lenses: builtIn}, tc.first, markedByNew)
			planning.excluded = []review.Exclusion{{Hunk: tc.excluded, Reason: trusted.Reason}}
			expectCited(reader)
			expectFile(reader, "base", "docs/old.md", "1\n2\n", nil)
			expectFile(reader, "base", "a.sql", "1\n2\n", nil)
			plan := validPlan()
			plan.Risks = []effect{{Does: "Lets guests read x.", Kind: allows, Citations: []review.CodeRef{*lines("b.py", 1, 2, "")}, AlreadyDecided: &quotation{CodeRef: *lines(tc.path, 1, 1, review.SideMergeBase), Quote: "1"}}}

			_, err := submit(t, planning, plan)

			require.NoError(t, err)
			assert.Equal(t, tc.risk, len(planning.Planned().Risks) == 1)
		})
	}
}

// Models leave out a document's emphasis, and break its lines elsewhere, when
// they copy its words.
func TestSubmitPlan_ADecisionIsQuotedByItsWordsAlone(t *testing.T) {
	planning, reader := newPlanning(t)
	expectCited(reader)
	expectFile(reader, "base", "docs/design.md", "**Guests** read\n`x`.\n", nil)
	plan := validPlan()
	plan.Risks = []effect{{Does: "Lets guests read x.", Kind: allows, Citations: []review.CodeRef{*lines("b.py", 1, 2, "")},
		AlreadyDecided: &quotation{CodeRef: *lines("docs/design.md", 1, 2, review.SideMergeBase), Quote: "guests read x"}}}

	_, err := submit(t, planning, plan)

	require.NoError(t, err)
	assert.Empty(t, planning.Planned().Risks)
}

func expectCited(reader *repository.MockReader) {
	expectFile(reader, "head", "lib/util.py", "a\nb\nc\n", nil)
	expectFile(reader, "base", "docs/x.md", "1\n2\n", nil)
	expectFile(reader, "head", "docs/x.md", "1\n2\n", nil)
	expectFile(reader, "base", "gone.md", "", fmt.Errorf("%w: gone.md", repository.ErrNotFound))
}

func TestSubmitPlan_RefusesAnEffectWhoseFactsDoNotHold(t *testing.T) {
	doc := lines("docs/x.md", 1, 1, review.SideMergeBase)
	for name, tc := range map[string]struct {
		effect effect
		reason string
	}{
		"no kind":                              {effect{}, `kind must be deletes_for_good, takes_away, allows or cannot_be_called_back, not ""`},
		"an unknown kind":                      {effect{Kind: "slows_down"}, `not "slows_down"`},
		"a copy of what is taken away":         {effect{Kind: takesAway, CopyKept: doc}, "gives copy_kept, which is not a fact of takes_away: leave it out"},
		"reachable what is taken away":         {effect{Kind: takesAway, Reachable: doc}, "gives reachable, which is not a fact of takes_away"},
		"someone relying on what is allowed":   {effect{Kind: allows, ReliedOn: doc}, "gives relied_on, which is not a fact of allows"},
		"a copy of what cannot be called back": {effect{Kind: cannotBeCalledBack, CopyKept: doc}, "gives copy_kept, which is not a fact of cannot_be_called_back"},
		"decided at the head":                  {effect{Kind: allows, AlreadyDecided: &quotation{CodeRef: *lines("docs/x.md", 1, 1, ""), Quote: "1"}}, "already_decided is cited at the merge base only"},
		"decided on the target since":          {effect{Kind: allows, AlreadyDecided: &quotation{CodeRef: *lines("docs/x.md", 1, 1, review.SideBase), Quote: "1"}}, "already_decided is cited at the merge base only"},
		"decided in words it does not hold":    {effect{Kind: allows, AlreadyDecided: &quotation{CodeRef: *lines("docs/x.md", 1, 1, review.SideMergeBase), Quote: "2"}}, "already_decided quotes words that docs/x.md lines 1–1 at the merge base does not hold"},
		"decided with no words":                {effect{Kind: allows, AlreadyDecided: &quotation{CodeRef: *lines("docs/x.md", 1, 1, review.SideMergeBase)}}, "already_decided quotes words that"},
		"a file that does not exist":           {effect{Kind: allows, AlreadyDecided: &quotation{CodeRef: *lines("gone.md", 1, 1, review.SideMergeBase), Quote: "1"}}, "already_decided gone.md does not exist at the merge base"},
		"lines that do not exist":              {effect{Kind: deletesForGood, Reachable: lines("docs/x.md", 9, 9, "")}, "reachable docs/x.md has 2 lines at the change's head, so there is no line 9"},
	} {
		t.Run(name, func(t *testing.T) {
			planning, reader := newPlanning(t)
			expectCited(reader)
			plan := validPlan()
			tc.effect.Does, tc.effect.Citations = "It changes x.", []review.CodeRef{*lines("a.py", 2, 2, "")}
			plan.Risks = append(plan.Risks, tc.effect)

			_, err := submit(t, planning, plan)

			assert.ErrorContains(t, err, "entry 2 of risks")
			assert.ErrorContains(t, err, tc.reason)
			assert.Equal(t, Planned{}, planning.Planned())
		})
	}
}

func TestSubmitPlan_SomethingIsTakenAwayOnlyByLinesTheChangeRemovesOrEdits(t *testing.T) {
	moved := editX
	moved.OldPath = "old/a.py"
	for name, tc := range map[string]struct {
		first review.Hunk
		cites []review.CodeRef
		risk  bool
	}{
		"an edited line as it was":        {editX, []review.CodeRef{*lines("a.py", 1, 3, review.SideMergeBase)}, true},
		"an edited line as it is":         {editX, []review.CodeRef{*lines("a.py", 2, 2, "")}, true},
		"a line under its old path":       {moved, []review.CodeRef{*lines("old/a.py", 2, 2, review.SideMergeBase)}, true},
		"an added line":                   {editX, []review.CodeRef{*lines("b.py", 1, 2, "")}, false},
		"an added line and an edited one": {editX, []review.CodeRef{*lines("b.py", 1, 2, ""), *lines("a.py", 2, 2, review.SideMergeBase)}, true},
	} {
		t.Run(name, func(t *testing.T) {
			planning, reader := newPlanningOf(t, rules.Rules{Lenses: builtIn}, tc.first, markedByNew)
			expectCited(reader)
			plan := validPlan()
			plan.Risks = []effect{{Does: "It changes x.", Kind: takesAway, Citations: tc.cites, ReliedOn: lines("docs/x.md", 1, 1, review.SideMergeBase)}}

			_, err := submit(t, planning, plan)

			require.NoError(t, err)
			var want []review.RiskFlag
			if tc.risk {
				want = []review.RiskFlag{{Source: review.RiskFromScout, Reason: "It changes x.", Citations: tc.cites}}
			}
			assert.Equal(t, want, planning.Planned().Risks)
		})
	}
}

// Nothing is silently lost: what the rules do not count is asked of the
// partition that holds the code cited, and of the first when none does, as when
// it is unchanged since the earlier review.
func TestSubmitPlan_AnEffectThatIsNotARiskIsAskedOfTheSpecialists(t *testing.T) {
	planning, reader := newPlanning(t)
	planning.scoping = Scoping{Since: earlierHead, Unchanged: []string{"h2"}}
	expectCited(reader)
	plan := validPlan()
	plan.Partitions[0].Hunks, plan.Partitions[1].Hunks = []string{"h1"}, []string{"h4"}
	plan.Risks = []effect{
		{Does: "Changes field y.", Kind: takesAway, Citations: []review.CodeRef{*lines("proto/x.proto", 3, 9, review.SideMergeBase)}},
		{Does: "Lets guests read x", Kind: allows, Citations: []review.CodeRef{*lines("b.py", 1, 2, "")}, AlreadyDecided: &quotation{CodeRef: *lines("docs/x.md", 1, 2, review.SideMergeBase), Quote: "1"}},
	}

	_, err := submit(t, planning, plan)

	require.NoError(t, err)
	planned := planning.Planned()
	assert.Empty(t, planned.Risks)
	assert.Equal(t, []string{"Does every caller of x expect 2?", "Lets guests read x (at b.py lines 1–2). Does the change stay within what docs/x.md lines 1–2 at the merge base decides?"},
		planned.Plan.Partitions[0].Assessment.Questions)
	assert.Equal(t, []string{"Is f tested?", "Changes field y (at proto/x.proto lines 3–9 at the merge base). Does anything still rely on what this takes away or changes?"},
		planned.Plan.Partitions[1].Assessment.Questions)
}
