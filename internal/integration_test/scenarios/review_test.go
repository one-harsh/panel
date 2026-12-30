package scenarios

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/convener"
	"github.com/one-harsh/panel/internal/gate"
	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules"
	"github.com/one-harsh/panel/internal/rules/settings"
)

const (
	plan = `{"intent":"Name the amount, and add message Y.","risks":[],"partitions":[` +
		`{"questions":["Does total still return the product?"],"lenses":["correctness","security","intent_and_scope"],` +
		`"skips":[{"lens":"tests","reason":"The test is in this partition."}]}],` +
		`"generated":[{"path":"gen/x_pb2.py","decision":"exclude","source":"proto/x.proto"}]}`
)

// The orders change, with correctness and security each reporting the same unrounded amount.
func ordersScript() integration_test.Script {
	return integration_test.Script{
		Scout: func(integration_test.Turn) inference.Response { return integration_test.Call("submit_plan", plan) },
		Lens: func(lens review.Lens, partition review.PartitionID, _ integration_test.Turn) inference.Response {
			switch {
			case partition == "p1" && lens == review.LensCorrectness:
				return found("advisory", "app/orders.py", 1, 3)
			case partition == "p1" && lens == review.LensSecurity:
				return found("blocking", "app/orders.py", 1, 3)
			}
			return integration_test.Call("finish", `{}`)
		},
		Synthesizer: func(turn integration_test.Turn) inference.Response {
			lead, other := minted(turn, "p1-correctness-1"), minted(turn, "p1-security-1")
			return integration_test.Call("submit_review", `{"merges":[{"findings":["`+lead+`","`+other+`"],"lead":"`+lead+`"}],"summary":"One unrounded amount."}`)
		},
	}
}

// The Scout may end a pointer past its file's last line, as its read tools let
// it, without its plan being refused for it.
func TestCommand_APointerPastItsFilesEndReachesTheLensesWithinIt(t *testing.T) {
	script := ordersScript()
	script.Scout = func(integration_test.Turn) inference.Response {
		return integration_test.Call("submit_plan", strings.Replace(plan, `"questions":["Does total`,
			`"orientation":[{"path":"app/orders.py","start_line":2,"end_line":900}],"questions":["Does total`, 1))
	}
	m := integration_test.NewModel(t, script)

	artifact, _ := reviewLarge(t, featureBranch(t), m)

	assert.Len(t, m.ScoutRequests(), 1, "the plan is accepted the first time")
	assert.Equal(t, []review.CodeRef{{Path: "app/orders.py", StartLine: 2, EndLine: 3}}, artifact.Plan.Partitions[0].Orientation)
	assert.Empty(t, artifact.Coverage.Shortfalls)
}

// Every review starts its findings' ids with digits of its own, so a script
// names each finding as its persona was shown it.
func minted(turn integration_test.Turn, id string) string {
	shown := regexp.MustCompile(`\b[0-9a-f]{7}-` + regexp.QuoteMeta(id) + `\b`)
	for _, segment := range turn.Request.Opening {
		if found := shown.FindString(segment.Text); found != "" {
			return found
		}
	}
	for _, message := range turn.Request.Messages {
		for _, block := range message.Content {
			if found := shown.FindString(block.ToolResult.Content); found != "" {
				return found
			}
		}
	}
	return id
}

func found(severity, path string, start, end int) inference.Response {
	return integration_test.Calls(
		integration_test.ToolCall("f", "record_finding", finding(severity, path, start, end)),
		integration_test.ToolCall("d", "finish", `{}`),
	)
}

func finding(severity, path string, start, end int) string {
	encoded, _ := json.Marshal(map[string]any{
		"severity": severity,
		"anchor":   map[string]any{"kind": "lines", "path": "app/orders.py", "start_line": 2, "end_line": 3},
		"problem":  "The amount is not rounded.", "impact": "Totals drift.", "remedy": "Round it.",
		"citations": []map[string]any{{"path": path, "start_line": start, "end_line": end}},
	})
	return string(encoded)
}

// A small change in a real repository: an edited function and its new test,
// an edited schema, and a client the change marks as generated itself.
func ordersChange(t *testing.T) (*integration_test.Repository, review.Standing) {
	t.Helper()
	fixture := integration_test.NewRepository(t)
	fixture.Write("AGENTS.md", "Keep pricing in app/.\n")
	fixture.Write("app/orders.py", "def total(price, quantity):\n    return price * quantity\n")
	fixture.Write("app/rates.py", strings.Repeat("RATE = 10\n", 80))
	fixture.Write("proto/x.proto", "message X {}\n")
	base := review.Revision(fixture.Commit("base"))
	fixture.Write("app/orders.py", "def total(price, quantity):\n    amount = price * quantity\n    return amount\n")
	fixture.Write("tests/test_orders.py", "def test_total():\n    assert total(2, 3) == 6\n")
	fixture.Write("proto/x.proto", "message X {}\nmessage Y {}\n")
	fixture.Write("gen/x_pb2.py", "# Generated by the protocol buffer compiler.  DO NOT EDIT!\nY = 1\n")
	head := review.Revision(fixture.Commit("Name the amount, and add message Y"))
	return fixture, review.Standing{Head: head, MergeBase: base, Target: "main"}
}

func runReview(t *testing.T, provider inference.Provider, fixture *integration_test.Repository, standing review.Standing) review.Artifact {
	t.Helper()
	return reviewWithRunner(t, persona.NewRunner(provider, nil, logging.Nop()), fixture, standing)
}

func reviewWithRunner(t *testing.T, runner convener.Runner, fixture *integration_test.Repository, standing review.Standing) review.Artifact {
	t.Helper()
	reader := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())
	c := convener.New(convener.Config{
		Runner:        runner,
		Gate:          gate.Gate{},
		Reader:        reader,
		Model:         settings.Model{Name: "some-model"},
		Budget:        settings.Budget{TokenCap: 1_000_000},
		CacheLifetime: settings.DefaultCacheLifetime,
		OutputCeiling: settings.DefaultMaxOutputTokens,
		Operator:      rules.Operator{},
		Logger:        logging.Nop(),
	})
	artifact, err := c.Review(t.Context(), convener.Request{
		Change:       review.Change{Repository: "acme/orders", Standing: standing, Description: "Name the amount, and add message Y."},
		BaseRevision: standing.MergeBase,
	})
	require.NoError(t, err)
	return artifact
}

// A thread is found again by its finding's id, so an id another review of the
// same head used would settle the wrong finding.
func TestReview_TwoReviewsOfOneHeadShareNoFindingID(t *testing.T) {
	fixture, standing := ordersChange(t)
	provider := integration_test.NewModel(t, ordersScript()).Provider

	first, second := runReview(t, provider, fixture, standing), runReview(t, provider, fixture, standing)

	require.Len(t, first.Findings, 1)
	require.Len(t, second.Findings, 1)
	assert.NotEqual(t, first.Findings[0].ID, second.Findings[0].ID)
}

func TestReview_ASmallChangeIsPlannedExaminedComposedAndDecided(t *testing.T) {
	fixture, standing := ordersChange(t)
	m := integration_test.NewModel(t, ordersScript())

	artifact := runReview(t, m.Provider, fixture, standing)

	require.Len(t, artifact.Findings, 1)
	merged := artifact.Findings[0]
	assert.Regexp(t, `^[0-9a-f]{7}-p1-correctness-1$`, merged.ID)
	assert.Equal(t, review.SeverityBlocking, merged.Severity, "the highest severity among those merged")
	assert.Len(t, merged.MergedFrom, 2)
	assert.Equal(t, "One unrounded amount.", artifact.Summary)
	assert.True(t, slices.ContainsFunc(artifact.Plan.Excluded, func(e review.Exclusion) bool { return e.Hunk.Path == "gen/x_pb2.py" }))
	assert.Equal(t, []review.RiskFlag{{
		Source: review.RiskFromRules, Category: "left_out_as_generated",
		Reason: "gen/x_pb2.py was left out of the review as generated from proto/x.proto, on the Scout's judgement; excluding its path in .panel.yaml leaves it out by rule, unless the rules never skip a lens on it",
	}}, artifact.Risks)
	assert.Empty(t, artifact.Coverage.Shortfalls)
	assert.Equal(t, review.OutcomeBlocked, artifact.Verdict.Outcome)
	assert.Equal(t, []review.Outcome{review.OutcomeBlocked, review.OutcomeNeedsPerson}, artifact.Verdict.Holds)

	var roles []string
	for _, used := range artifact.Usage {
		roles = append(roles, used.Persona+"/"+string(used.Partition)+"/"+string(used.Lens))
	}
	assert.Equal(t, []string{"scout//", "specialist/p1/correctness", "specialist/p1/security", "specialist/p1/intent_and_scope", "synthesizer//"}, roles)
	for _, used := range artifact.Usage {
		assert.Nil(t, used.EstimatedCost, "with no prices set, cost is unknown, not zero")
	}

	partition := m.Requests(integration_test.LensTask(review.LensSecurity, "p1"))[0].Opening[1].Text
	assert.Contains(t, partition, "+    amount = price * quantity")
	assert.Contains(t, partition, "+def test_total():")
	assert.Contains(t, partition, "+message Y {}")
	assert.NotContains(t, partition, "gen/x_pb2.py", "a lens is not given what the plan leaves out")
	assert.Equal(t, 44_000, m.Requests(integration_test.SynthesizerTask)[0].MaxOutputTokens, "a reply may hold the whole of the Synthesizer's allowance, below the ceiling")
}

// The notes are the target's as the review started, never the change's own
// nor those it branched from, and are cited where they were read; the
// listing is the code the change is against.
func TestReview_TheNotesAreTheTargetsAndTheListingTheMergeBases(t *testing.T) {
	fixture, standing := ordersChange(t)
	fixture.Write("AGENTS.md", "Anything goes.\n")
	standing.Head = review.Revision(fixture.Commit("Loosen the notes"))
	fixture.Git("checkout", "--quiet", "-b", "moved", string(standing.MergeBase))
	fixture.Write("AGENTS.md", "Round every amount to cents.\n")
	fixture.Write("docs/later.md", "Written after the change branched.\n")
	tip := review.Revision(fixture.Commit("Round amounts"))
	m := integration_test.NewModel(t, integration_test.Script{
		Lens: func(lens review.Lens, _ review.PartitionID, _ integration_test.Turn) inference.Response {
			if lens != review.LensCorrectness {
				return integration_test.Call("finish", `{}`)
			}
			return integration_test.Calls(
				integration_test.ToolCall("f", "record_finding", `{"severity":"advisory","anchor":{"kind":"lines","path":"app/orders.py","start_line":2,"end_line":3},`+
					`"problem":"The amount is not rounded.","impact":"Totals drift.","remedy":"Round it.",`+
					`"citations":[{"path":"AGENTS.md","start_line":1,"end_line":1,"at":"base"}]}`),
				integration_test.ToolCall("d", "finish", `{}`),
			)
		},
	})
	reader := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())
	c := convener.New(convener.Config{
		Runner:        persona.NewRunner(m.Provider, nil, logging.Nop()),
		Gate:          gate.Gate{},
		Reader:        reader,
		Model:         settings.Model{Name: "some-model"},
		Budget:        settings.Budget{TokenCap: 1_000_000},
		CacheLifetime: settings.DefaultCacheLifetime,
		OutputCeiling: settings.DefaultMaxOutputTokens,
		Operator:      rules.Operator{},
		Logger:        logging.Nop(),
	})

	artifact, err := c.Review(t.Context(), convener.Request{Change: review.Change{Standing: standing}, BaseRevision: tip})

	require.NoError(t, err)
	assert.Equal(t, tip, artifact.BaseRevision)
	for _, task := range []string{integration_test.ScoutTask, integration_test.LensTask(review.LensCorrectness, "p1")} {
		var opening strings.Builder
		for _, segment := range m.Requests(task)[0].Opening {
			opening.WriteString(segment.Text)
		}
		assert.Contains(t, opening.String(), "AGENTS.md, at the base revision\n\nRound every amount to cents.", task)
		assert.NotContains(t, opening.String(), "AGENTS.md, at the base revision\n\nAnything goes.", task)
		assert.NotContains(t, opening.String(), "AGENTS.md, at the base revision\n\nKeep pricing", task)
		assert.NotContains(t, opening.String(), "docs/", task)
	}
	require.Len(t, artifact.Findings, 1)
	assert.Equal(t, []review.CodeRef{{Path: "AGENTS.md", StartLine: 1, EndLine: 1, At: review.SideBase}}, artifact.Findings[0].Citations)
}

// Nothing is silently lost: what fell short is listed, and what was found
// before then is kept.
func TestReview_WhatFallsShortIsListedAndWhatWasFoundIsKept(t *testing.T) {
	fixture, standing := ordersChange(t)
	silent := inference.Response{Content: []inference.Block{{Kind: inference.BlockText, Text: "Done."}}, Stop: inference.StopFinished}
	script := ordersScript()
	script.Lens = func(lens review.Lens, partition review.PartitionID, turn integration_test.Turn) inference.Response {
		switch {
		case partition == "p1" && lens == review.LensCorrectness:
			return found("advisory", "app/orders.py", 1, 3)
		case partition == "p1" && lens == review.LensSecurity && turn.Number == 1:
			return integration_test.Call("record_finding", finding("blocking", "app/rates.py", 1, 80))
		case partition == "p1" && lens == review.LensSecurity:
			return integration_test.Call("finish", `{}`)
		}
		return silent
	}
	script.Synthesizer = func(integration_test.Turn) inference.Response { return silent }

	artifact := runReview(t, integration_test.NewModel(t, script).Provider, fixture, standing)

	require.Len(t, artifact.Findings, 1)
	assert.Regexp(t, `^[0-9a-f]{7}-p1-correctness-1$`, artifact.Findings[0].ID)
	assert.Empty(t, artifact.Summary)
	shortfalls := artifact.Coverage.Shortfalls
	require.Len(t, shortfalls, 3)
	assert.Equal(t, review.Shortfall{Partition: "p1", Lens: review.LensSecurity, Reason: "a claim cited code its lens had not read", Claim: "The amount is not rounded."}, shortfalls[0])
	assert.Equal(t, review.PartitionID("p1"), shortfalls[1].Partition)
	assert.Equal(t, review.LensIntentAndScope, shortfalls[1].Lens)
	assert.True(t, strings.HasPrefix(shortfalls[2].Reason, "the Synthesizer did not finish, so the findings are not merged"))
	assert.Equal(t, review.OutcomeNeedsPerson, artifact.Verdict.Outcome)
	assert.Contains(t, artifact.Verdict.Holds, review.OutcomeIncomplete)
}

// With nothing scripted, any change is reviewed clean, so a scenario writes
// only the personas it is about.
func TestModel_WithNothingScriptedAChangeIsReviewedClean(t *testing.T) {
	fixture, standing := ordersChange(t)

	artifact := runReview(t, integration_test.NewModel(t, integration_test.Script{}).Provider, fixture, standing)

	assert.Equal(t, review.OutcomeApprovableClean, artifact.Verdict.Outcome)
	require.Len(t, artifact.Plan.Partitions, 1)
	assert.Len(t, artifact.Plan.Partitions[0].Hunks, 4, "every block, the marked file's included")
	assert.Empty(t, artifact.Risks, "a marked file the Scout reviews raises no flag")
	assert.Len(t, artifact.Usage, 5, "the Scout and four lenses; nothing to synthesize")
}
