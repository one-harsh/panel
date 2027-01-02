package kit

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules"
	"github.com/one-harsh/panel/internal/tools"
	"github.com/one-harsh/panel/internal/tools/declare"
)

func specialist(t *testing.T, lens review.Lens) Specialist {
	change := review.Change{Standing: review.Standing{Head: "head", MergeBase: "base", Target: "main"}}
	return NewSpecialist(repository.NewMockReader(t), change, "tip", lens, "p1", "7c41e0a9d2b6", nil, false, logging.Nop())
}

// Shared inputs, separate reasoning: lenses on one partition share an opening,
// and tool definitions are sent ahead of it.
func TestSpecialist_EveryLensIsGivenTheSameToolsInTheSameOrder(t *testing.T) {
	encoded := func(lens review.Lens) string {
		raw, err := json.Marshal(specialist(t, lens).Box.Definitions())
		require.NoError(t, err)
		return string(raw)
	}

	correctness := encoded(review.LensCorrectness)
	for _, lens := range []review.Lens{review.LensSecurity, review.LensIntentAndScope, review.LensTests} {
		assert.Equal(t, correctness, encoded(lens), lens)
	}

	box := specialist(t, review.LensCorrectness).Box
	var kinds []string
	for _, definition := range box.Definitions() {
		kind, ok := box.Kind(definition.Name)
		require.True(t, ok)
		kinds = append(kinds, definition.Name+":"+string(kind))
	}
	assert.Equal(t, []string{
		"read_file:read", "search:read", "list_directory:read", "find_files:read", "file_history:read", "diff:read", "blame:read", "show_commit:read",
		"record_finding:declare", "retract_finding:declare", "finish:declare",
	}, kinds)
}

func TestSpecialist_WhatItWasGivenCountsAsReadAndFinishingEndsIt(t *testing.T) {
	s := specialist(t, review.LensSecurity)
	s.Reads.Mark(review.CodeRef{Path: "a.go", StartLine: 1, EndLine: 10})

	recorded, err := s.Box.Run(t.Context(), "record_finding", json.RawMessage(
		`{"severity":"advisory","anchor":{"kind":"change"},"problem":"p","impact":"i","remedy":"r",`+
			`"citations":[{"path":"a.go","start_line":2,"end_line":3}]}`))
	require.NoError(t, err)
	assert.Equal(t, "Recorded as 7c41e0a-p1-security-1.", recorded)

	assert.False(t, s.Box.Finished())
	_, err = s.Box.Run(t.Context(), "finish", json.RawMessage(`{}`))
	require.NoError(t, err)
	assert.True(t, s.Box.Finished())
	assert.Len(t, s.Declarations.Declared(t.Context()).Findings, 1)
}

func TestScout_ReadsWithTheLensesToolsAndDeclaresOnlyAPlan(t *testing.T) {
	scout := NewScout(repository.NewMockReader(t), tools.Trees{Standing: review.Standing{Head: "head", MergeBase: "base"}, Base: "tip"},
		map[string][]review.Hunk{"h1": {{Path: "a.py", NewStart: 1, NewLines: 1}}}, nil, nil, nil,
		rules.Rules{Lenses: []review.Lens{review.LensCorrectness, review.LensSecurity, review.LensIntentAndScope, review.LensTests}}, declare.Scoping{}, logging.Nop())

	var kinds []string
	for _, definition := range scout.Box.Definitions() {
		kind, ok := scout.Box.Kind(definition.Name)
		require.True(t, ok)
		kinds = append(kinds, definition.Name+":"+string(kind))
	}
	assert.Equal(t, []string{
		"read_file:read", "search:read", "list_directory:read", "find_files:read", "file_history:read", "diff:read", "blame:read", "show_commit:read",
		"submit_plan:declare",
	}, kinds)

	assert.False(t, scout.Box.Finished())
	_, err := scout.Box.Run(t.Context(), "submit_plan", json.RawMessage(
		`{"intent":"i","risks":[],"partitions":[{"hunks":["h1"],"questions":["q?"],"lenses":["correctness","security","intent_and_scope","tests"]}]}`))
	require.NoError(t, err)
	assert.True(t, scout.Box.Finished())
	assert.Len(t, scout.Planning.Planned().Plan.Partitions, 1)
}

func TestScout_ReadsBlocksOnlyOfAChangePlannedFromAMap(t *testing.T) {
	scout := NewScout(repository.NewMockReader(t), tools.Trees{}, nil, tools.Blocks{{Number: "h1"}}, nil, nil, rules.Rules{}, declare.Scoping{}, logging.Nop())

	kind, offered := scout.Box.Kind("read_blocks")
	assert.True(t, offered)
	assert.Equal(t, tools.KindRead, kind)
}

func TestReplies_ReadsAndAnswersForItsRisksAlone(t *testing.T) {
	change := review.Change{Standing: review.Standing{Head: "head", MergeBase: "base", Target: "main"}}
	replies := NewReplies(repository.NewMockReader(t), change, "tip", nil, map[review.RiskID]int{"r1": 1}, logging.Nop())

	var names []string
	for _, definition := range replies.Box.Definitions() {
		names = append(names, definition.Name)
	}
	assert.Equal(t, []string{"read_file", "search", "list_directory", "find_files", "file_history", "diff", "blame", "show_commit", "answer_risk"}, names)
	assert.False(t, replies.Box.Finished())
	_, err := replies.Box.Run(t.Context(), "answer_risk", json.RawMessage(`{"id":"r1","result":"holds","reason":"Nothing keeps a copy."}`))
	require.NoError(t, err)
	assert.True(t, replies.Box.Finished())
}

func TestAnswering_ReadsAndGivesItsAnswerAlone(t *testing.T) {
	answering := NewAnswering(repository.NewMockReader(t), tools.Trees{}, review.Change{}, tools.Blocks{{Number: "h1"}}, "7c41e0a9d2b6", nil, logging.Nop())

	var names []string
	for _, definition := range answering.Box.Definitions() {
		names = append(names, definition.Name)
	}
	assert.Equal(t, []string{"read_file", "search", "list_directory", "find_files", "file_history", "diff", "blame", "show_commit", "read_blocks", "submit_answer"}, names)
	assert.False(t, answering.Box.Finished())
	_, err := answering.Box.Run(t.Context(), "submit_answer", json.RawMessage(`{"text":"No.","citations":[],"may_change_verdict":false}`))
	require.NoError(t, err)
	assert.True(t, answering.Box.Finished())
}

func TestSynthesizer_HasOnlyItsDeclarationAndSubmittingEndsIt(t *testing.T) {
	synthesizer := NewSynthesizer(nil, []review.Finding{{ID: "p1-tests-1", Lens: review.LensTests, Anchor: review.Anchor{Kind: review.AnchorChange}}}, nil, logging.Nop())

	var names []string
	for _, definition := range synthesizer.Box.Definitions() {
		names = append(names, definition.Name)
	}
	assert.Equal(t, []string{"submit_review"}, names)

	assert.False(t, synthesizer.Box.Finished())
	_, err := synthesizer.Box.Run(t.Context(), "submit_review", json.RawMessage(`{"summary":"One test gap."}`))
	require.NoError(t, err)
	assert.True(t, synthesizer.Box.Finished())
	assert.Len(t, synthesizer.Synthesis.Reviewed().Findings, 1)
}

// Tool definitions are sent ahead of the opening a re-check shares with the
// partitions' lenses, so in a review that re-checks all are given the same.
func TestRecheck_IsGivenTheToolsEveryLensOfItsReviewIs(t *testing.T) {
	change := review.Change{Standing: review.Standing{Head: "head", MergeBase: "base", Target: "main"}}
	beside := NewSpecialist(repository.NewMockReader(t), change, "tip", review.LensSecurity, "p1", "7c41e0a9d2b6", nil, true, logging.Nop())
	recheck := NewRecheck(repository.NewMockReader(t), change, "tip", review.LensTests, "7c41e0a9d2b6", nil, []declare.Earlier{{Finding: review.Finding{ID: "e1"}}}, logging.Nop())

	assert.Equal(t, beside.Box.Definitions(), recheck.Box.Definitions())
	kind, offered := recheck.Box.Kind("recheck_finding")
	assert.True(t, offered)
	assert.Equal(t, tools.KindDeclare, kind)

	_, err := recheck.Box.Run(t.Context(), "recheck_finding", json.RawMessage(`{"id":"e1","result":"holds"}`))
	require.NoError(t, err)
	_, err = recheck.Box.Run(t.Context(), "finish", nil)
	require.NoError(t, err)
	assert.True(t, recheck.Box.Finished())
	assert.Equal(t, review.LensTests, recheck.Declarations.Declared(t.Context()).Rechecked["e1"].Lens)
}
