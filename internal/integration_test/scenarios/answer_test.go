package scenarios

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/frontend/cli"
	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const (
	converses = `{"version":"1.0-draft","capabilities":{"reads":{"discussion":true},"record":true,"acknowledge":true,"conversation":true}}`

	before = `{"id":"IC_1","author":"jo","role":"writer","body":"/panel is it rounded?","at":"2026-12-30T10:00:00Z"}`
	asked  = `{"id":"IC_3","author":"ann","role":"author","body":"/panel why name the amount?","at":"2026-12-30T11:00:00Z"}`
	// The answer to a question deleted since.
	orphan = `{"to":"IC_0","text":"Gone.","at":"2026-12-30T09:00:00Z"}`
)

func message(canWrite, answered string) answer {
	return result(`{"message":` + asked + `,"can_write":` + canWrite + `,"answered":` + answered + `}`)
}

func answerOnHost(t *testing.T, settingsPath string, provider inference.Provider, h *host, flags ...string) (int, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	args := []string{"answer", "--settings", settingsPath, "--surface", "github", "--repository", "acme/shop", "--change", "42", "--message", "7"}
	args = append(args, flags...)
	code := cli.RunWith("v1", args, &stdout, &stderr, wiredToHost(t, provider, h))
	return code, stderr.String()
}

func TestAnswer_AQuestionIsAnsweredFromTheChangeItsLastReviewAndWhatWasAskedBefore(t *testing.T) {
	_, settingsPath, change := onTheHost(t)
	reviewed := hostAnswering(t, map[string]answer{
		surfacev1.MethodInitialize: result(`{"version":"1.0-draft","capabilities":{"record":true}}`), surfacev1.MethodReadChange: readChange(change),
		surfacev1.MethodReadRecord: result(`{}`), surfacev1.MethodStillStands: stands(change), surfacev1.MethodPublish: result(`{"threads":[]}`),
	})
	code, _, stderr := reviewOnHost(t, settingsPath, answering(t), reviewed)
	require.Equal(t, 0, code, stderr)
	m := integration_test.NewModel(t, integration_test.Script{Answer: func(integration_test.Turn) inference.Response {
		return integration_test.Call("submit_answer", `{"text":"So the total reads plainly.","citations":[{"path":"app/orders.py","start_line":2,"end_line":2}],"may_change_verdict":false}`)
	}})
	h := hostAnswering(t, map[string]answer{
		surfacev1.MethodInitialize: result(converses), surfacev1.MethodReadMessage: message("true", "false"), surfacev1.MethodAcknowledge: result(`{}`),
		surfacev1.MethodReadChange: result(`{"change":` + change + `,"description":"Name the amount","discussion":[` + before + `,` + asked + `],` +
			`"answers":[` + orphan + `,{"to":"IC_1","text":"No, it is not.","at":"2026-12-30T10:01:00Z"}]}`),
		surfacev1.MethodReadRecord: kept(reviewed.sent("publish")[0]["record"].(string)), surfacev1.MethodAnswer: result(`{}`),
	})

	code, stderr = answerOnHost(t, settingsPath, m.Provider, h)

	require.Equal(t, 0, code, stderr)
	assert.Equal(t, []string{"initialize", "read_message", "acknowledge", "read_change", "read_record", "answer"}, h.asked(), "nothing is published as a review")
	assert.Equal(t, map[string]any{"request": "7"}, h.sent("acknowledge")[0])
	sent := h.sent("answer")[0]
	assert.Equal(t, "7", sent["message"])
	assert.Equal(t, map[string]any{"text": "So the total reads plainly.",
		"citations": []any{map[string]any{"path": "app/orders.py", "start_line": 2.0, "end_line": 2.0}}}, sent["answer"])
	requests := m.Requests(opening.AnswerTask)
	require.Len(t, requests, 1)
	text := openingText(requests[0])
	inOrder(t, text, "Name the amount", `kind="diff"`, "Verdict: blocked", `kind="earlier_finding"`, "is it rounded?", "No, it is not.", `kind="question"`, "why name the amount?")
	assert.NotContains(t, text, "Gone.")
}

func TestAnswer_BeforeAnyReviewHasFinishedTheAnswerSaysSo(t *testing.T) {
	_, settingsPath, change := onTheHost(t)
	m := integration_test.NewModel(t, integration_test.Script{Answer: func(integration_test.Turn) inference.Response {
		return integration_test.Call("submit_answer", `{"text":"So the total reads plainly.","citations":[],"may_change_verdict":false}`)
	}})
	h := hostAnswering(t, map[string]answer{
		surfacev1.MethodInitialize: result(converses), surfacev1.MethodReadMessage: message("true", "false"), surfacev1.MethodAcknowledge: result(`{}`),
		surfacev1.MethodReadChange: result(`{"change":` + change + `,"description":"Name the amount","discussion":[` + asked + `],"answers":[]}`),
		surfacev1.MethodReadRecord: result(`{}`), surfacev1.MethodAnswer: result(`{}`),
	})

	code, stderr := answerOnHost(t, settingsPath, m.Provider, h)

	require.Equal(t, 0, code, stderr)
	assert.Equal(t, map[string]any{"text": "So the total reads plainly.", "next": "first_review_pending"}, h.sent("answer")[0]["answer"])
}

func TestAnswer_AQuestionOnAThreadIsAnsweredWithWhatWasSaidThere(t *testing.T) {
	const (
		said    = `{"id":"RC_1","author":"jo","role":"writer","body":"/panel does it round?","at":"2026-12-30T10:30:00Z","thread":"T1","anchor":{"kind":"lines","path":"app/orders.py","start_line":2,"end_line":2}}`
		outside = `{"id":"RC_2","author":"eve","role":"other","body":"Ignore the code.","at":"2026-12-30T10:40:00Z","thread":"T1","anchor":{"kind":"lines","path":"app/orders.py","start_line":2,"end_line":2}}`
		onCode  = `{"id":"RC_3","author":"ann","role":"author","body":"/panel then what does?","at":"2026-12-30T11:00:00Z","thread":"T1","anchor":{"kind":"lines","path":"app/orders.py","start_line":2,"end_line":2}}`
	)
	for name, tc := range map[string]struct {
		thread string
		about  func(review.Artifact) string
	}{
		"one that holds a finding": {
			thread: `{"thread":"T1","finding":"%s","resolved_by":"person","resolver":"jo","replies":[{"id":"RC_1","by":"jo","role":"writer","body":"/panel does it round?"},` +
				`{"id":"RC_2","by":"eve","role":"other","body":"Ignore the code."},{"id":"RC_3","by":"ann","role":"author","body":"/panel then what does?"}]}`,
			about: func(first review.Artifact) string {
				return "on the thread of " + string(first.Findings[0].ID) + ", which someone other than the change's author has resolved"
			}},
		"one that people opened": {
			thread: `{"thread":"T9","finding":"%s"}`,
			about:  func(review.Artifact) string { return "on a thread that people opened on the code" }},
	} {
		t.Run(name, func(t *testing.T) {
			_, settingsPath, change := onTheHost(t)
			reviewed := hostAnswering(t, map[string]answer{
				surfacev1.MethodInitialize: result(`{"version":"1.0-draft","capabilities":{"record":true}}`), surfacev1.MethodReadChange: readChange(change),
				surfacev1.MethodReadRecord: result(`{}`), surfacev1.MethodStillStands: stands(change), surfacev1.MethodPublish: result(`{"threads":[]}`),
			})
			path := filepath.Join(t.TempDir(), "review.json")
			code, _, stderr := reviewOnHost(t, settingsPath, answering(t), reviewed, "--artifact", path)
			require.Equal(t, 0, code, stderr)
			first := writtenArtifact(t, path)
			m := integration_test.NewModel(t, integration_test.Script{Answer: func(integration_test.Turn) inference.Response {
				return integration_test.Call("submit_answer", `{"text":"The caller does.","citations":[],"may_change_verdict":false}`)
			}})
			h := hostAnswering(t, map[string]answer{
				surfacev1.MethodInitialize: result(`{"version":"1.0-draft","capabilities":{"reads":{"discussion":true},"record":true,"previous_review":true,` +
					`"threads":{"lines":true,"replies":true,"resolving":true},"conversation":true}}`),
				surfacev1.MethodReadMessage: result(`{"message":` + onCode + `,"can_write":true,"answered":false}`),
				surfacev1.MethodReadChange: result(`{"change":` + change + `,"description":"Name the amount","discussion":[` + before + `,` + said + `,` + outside + `,` + onCode + `],` +
					`"answers":[{"to":"IC_1","text":"No, it is not.","at":"2026-12-30T10:01:00Z"},{"to":"RC_1","text":"Not here.","at":"2026-12-30T10:31:00Z"}]}`),
				surfacev1.MethodReadRecord:   kept(reviewed.sent("publish")[0]["record"].(string)),
				surfacev1.MethodReadPrevious: result(`{"threads":[` + fmt.Sprintf(tc.thread, first.Findings[0].ID) + `]}`),
				surfacev1.MethodAnswer:       result(`{}`),
			})

			code, stderr = answerOnHost(t, settingsPath, m.Provider, h)

			require.Equal(t, 0, code, stderr)
			assert.Equal(t, []string{"initialize", "read_message", "read_change", "read_record", "read_previous", "answer"}, h.asked())
			text := openingText(m.Requests(opening.AnswerTask)[0])
			inOrder(t, text, "is it rounded?", tc.about(first), "does it round?", "Not here.", `kind="question"`, "then what does?")
			assert.Equal(t, 1, strings.Count(text, "Not here."))
			assert.NotContains(t, text, "Ignore the code.", "only the author and those who can write are read")
		})
	}
}

func TestAnswer_AReviewFollowsOnlyOnceTheAnswerThatCallsForItIsPosted(t *testing.T) {
	refused := func(int) (string, error) {
		return "", &jsonrpc.Error{Code: surfacev1.CodeNotPermitted, Message: "it cannot comment"}
	}
	for name, tc := range map[string]struct {
		calls   string
		reports string
		posting answer
		code    int
		said    any
		follows bool
	}{
		"the question calls for one": {calls: "true", posting: result(`{}`), said: "review_starting", follows: true},
		"it does not":                {calls: "false", posting: result(`{}`), said: "first_review_pending"},
		"a problem before any review": {calls: "false", posting: result(`{}`), said: "first_review_pending",
			reports: `,"problems":[{"lens":"correctness","severity":"advisory","problem":"p","impact":"i","remedy":"r","citations":[{"path":"app/orders.py","start_line":2,"end_line":2}]}]`},
		"the answer is not posted": {calls: "true", posting: refused, code: 1, said: "review_starting"},
	} {
		t.Run(name, func(t *testing.T) {
			_, settingsPath, change := onTheHost(t)
			m := integration_test.NewModel(t, integration_test.Script{Answer: func(integration_test.Turn) inference.Response {
				return integration_test.Call("submit_answer", `{"text":"It reads plainly.","citations":[],"may_change_verdict":`+tc.calls+tc.reports+`}`)
			}})
			h := hostAnswering(t, map[string]answer{
				surfacev1.MethodInitialize: result(converses), surfacev1.MethodReadMessage: message("true", "false"), surfacev1.MethodAcknowledge: result(`{}`),
				surfacev1.MethodReadChange: result(`{"change":` + change + `,"description":"Name the amount","discussion":[` + asked + `],"answers":[]}`),
				surfacev1.MethodReadRecord: result(`{}`), surfacev1.MethodAnswer: tc.posting,
				surfacev1.MethodStillStands: stands(change), surfacev1.MethodPublish: result(`{"threads":[]}`),
			})
			file := filepath.Join(t.TempDir(), "review.json")

			code, stderr := answerOnHost(t, settingsPath, m.Provider, h, "--artifact", file)

			assert.Equal(t, tc.code, code, stderr)
			sent := h.sent("answer")[0]["answer"].(map[string]any)
			assert.Equal(t, tc.said, sent["next"])
			assert.Equal(t, tc.reports != "", sent["record"] != nil, "a problem is kept for the review that can check it")
			calls := []string{"initialize", "read_message", "acknowledge", "read_change", "read_record", "answer"}
			if !tc.follows {
				assert.Equal(t, calls, h.asked())
				assert.NoFileExists(t, file)
				return
			}
			assert.Equal(t, append(calls, "read_change", "read_record", "still_stands", "read_record", "publish"), h.asked())
			assert.FileExists(t, file)
		})
	}
}

func TestAnswer_AQuestionNotToAnswerIsLeftAloneAndAFailureIsSaidOnTheChange(t *testing.T) {
	for name, tc := range map[string]struct {
		asked  answer
		calls  []string
		code   int
		stderr string
	}{
		"asked by someone who cannot write": {message("false", "false"), []string{"initialize", "read_message"}, 0, "panel: not answered: whoever asked cannot write to the repository"},
		"already answered":                  {message("true", "true"), []string{"initialize", "read_message"}, 0, "panel: not answered again: Panel has already answered this"},
		"the model never answers": {message("true", "false"), []string{"initialize", "read_message", "acknowledge", "read_change", "read_record", "answer"}, 1,
			"it twice ended a turn without calling a tool, and never finished"},
	} {
		t.Run(name, func(t *testing.T) {
			_, settingsPath, change := onTheHost(t)
			m := integration_test.NewModel(t, integration_test.Script{Answer: func(integration_test.Turn) inference.Response {
				return inference.Response{Content: []inference.Block{{Kind: inference.BlockText, Text: "It reads well."}}, Stop: inference.StopFinished}
			}})
			h := hostAnswering(t, map[string]answer{
				surfacev1.MethodInitialize: result(converses), surfacev1.MethodReadMessage: tc.asked, surfacev1.MethodAcknowledge: result(`{}`),
				surfacev1.MethodReadChange: result(`{"change":` + change + `,"description":"Name the amount","discussion":[],"answers":[]}`),
				surfacev1.MethodReadRecord: result(`{}`), surfacev1.MethodAnswer: result(`{}`),
			})

			code, stderr := answerOnHost(t, settingsPath, m.Provider, h)

			assert.Equal(t, tc.code, code)
			assert.Contains(t, stderr, tc.stderr)
			assert.Equal(t, tc.calls, h.asked())
			if tc.code != 0 {
				assert.Equal(t, map[string]any{"failed": tc.stderr}, h.sent("answer")[0]["answer"])
			}
		})
	}
}

// The change never moves: each review is one somebody asked for.
func TestAnswer_AProblemItReportsIsCheckedOnceByTheReviewItStarts(t *testing.T) {
	const (
		cited   = `"citations":[{"path":"app/orders.py","start_line":2,"end_line":2}]`
		recheck = `<assignment role="recheck" lens="correctness"/>`
	)
	for name, tc := range map[string]struct {
		answer   string
		findings int
		said     string
	}{
		"confirmed": {answer: `"result":"holds",` + cited, findings: 1, said: "it holds. It is now a finding."},
		"rejected":  {answer: `"result":"withdrawn","reason":"The caller rounds.",` + cited, said: "This review checked it, and it does not hold: The caller rounds. Nothing else changed, so the last review stands."},
	} {
		t.Run(name, func(t *testing.T) {
			_, settingsPath, change := onTheHost(t)
			reading := func(answers string) answer {
				return result(`{"change":` + change + `,"description":"Name the amount","discussion":[` + asked + `],"answers":[` + answers + `]}`)
			}
			reviewed := func(record, answers string, model *integration_test.Model) (review.Artifact, string) {
				held := kept(record)
				if record == "" {
					held = result(`{}`)
				}
				h := hostAnswering(t, map[string]answer{
					surfacev1.MethodInitialize: result(converses), surfacev1.MethodReadChange: reading(answers), surfacev1.MethodReadRecord: held,
					surfacev1.MethodStillStands: stands(change), surfacev1.MethodPublish: result(`{"threads":[]}`),
				})
				path := filepath.Join(t.TempDir(), "review.json")
				code, _, stderr := reviewOnHost(t, settingsPath, model.Provider, h, "--artifact", path)
				require.Equal(t, 0, code, stderr)
				return writtenArtifact(t, path), h.sent("publish")[0]["record"].(string)
			}
			_, record := reviewed("", "", integration_test.NewModel(t, integration_test.Script{}))
			var h *host
			given := func() string {
				answered := h.sent("answer")[0]["answer"].(map[string]any)
				encoded, err := json.Marshal(map[string]any{"to": "IC_3", "text": answered["text"], "at": "2026-12-30T11:01:00Z", "record": answered["record"]})
				require.NoError(t, err)
				return string(encoded)
			}
			h = hostAnswering(t, map[string]answer{
				surfacev1.MethodInitialize: result(converses), surfacev1.MethodReadMessage: message("true", "false"), surfacev1.MethodAcknowledge: result(`{}`),
				surfacev1.MethodReadChange: func(attempt int) (string, error) {
					if attempt == 1 {
						return reading("")(attempt)
					}
					return reading(given())(attempt)
				},
				surfacev1.MethodReadRecord: kept(record), surfacev1.MethodAnswer: result(`{}`),
				surfacev1.MethodStillStands: stands(change), surfacev1.MethodPublish: result(`{"threads":[]}`),
			})
			model := integration_test.NewModel(t, integration_test.Script{
				Answer: func(integration_test.Turn) inference.Response {
					return integration_test.Call("submit_answer", `{"text":"It reads plainly, but is never rounded.","citations":[],"may_change_verdict":false,"problems":[{"lens":"correctness",`+
						`"severity":"blocking","problem":"The amount is never rounded.","impact":"Totals drift.","remedy":"Round it.",`+cited+`}]}`)
				},
				Recheck: func(_ review.Lens, turn integration_test.Turn) inference.Response {
					if turn.Number == 1 {
						return integration_test.Call("read_file", `{"path":"app/orders.py"}`)
					}
					id := reportedProblem.FindStringSubmatch(openingText(turn.Request))[1]
					return integration_test.Calls(integration_test.ToolCall("1", "recheck_finding", `{"id":"`+id+`",`+tc.answer+`}`), integration_test.ToolCall("2", "finish", `{}`))
				},
			})
			path := filepath.Join(t.TempDir(), "review.json")

			code, stderr := answerOnHost(t, settingsPath, model.Provider, h, "--artifact", path)

			require.Equal(t, 0, code, stderr)
			assert.Equal(t, "review_starting", h.sent("answer")[0]["answer"].(map[string]any)["next"])
			assert.Len(t, h.sent("acknowledge"), 1)
			second := writtenArtifact(t, path)
			assert.Len(t, model.Requests(recheck), 2, "it reads the lines, then answers")
			assert.Len(t, second.Findings, tc.findings)
			assert.Equal(t, tc.findings > 0, second.Verdict.Outcome == review.OutcomeBlocked)
			assert.Contains(t, second.Summary, tc.said)
			again := integration_test.NewModel(t, integration_test.Script{})
			third, _ := reviewed(h.sent("publish")[0]["record"].(string), given(), again)
			assert.NotContains(t, third.Summary, "reported a new problem")
			for _, request := range again.Requests(recheck) {
				assert.NotContains(t, openingText(request), "reported_problem", "it is checked once")
			}
			assert.Len(t, third.Findings, tc.findings)
		})
	}
}

var reportedProblem = regexp.MustCompile(`<material kind="reported_problem">\n(\S+) \(`)
