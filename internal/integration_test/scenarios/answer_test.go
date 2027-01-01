package scenarios

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/frontend/cli"
	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/persona/opening"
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
		return integration_test.Call("submit_answer", `{"text":"So the total reads plainly.","citations":[{"path":"app/orders.py","start_line":2,"end_line":2}],"may_change_verdict":true}`)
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
	assert.Equal(t, map[string]any{"text": "So the total reads plainly.", "next": "ask_for_review",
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

func TestAnswer_AReviewIsWantedOnlyOnceTheAnswerThatCallsForItIsPosted(t *testing.T) {
	refused := func(int) (string, error) {
		return "", &jsonrpc.Error{Code: surfacev1.CodeNotPermitted, Message: "it cannot comment"}
	}
	for name, tc := range map[string]struct {
		calls   string
		posting answer
		code    int
		said    any
		wanted  bool
	}{
		"the question calls for one": {calls: "true", posting: result(`{}`), said: "review_starting", wanted: true},
		"it does not":                {calls: "false", posting: result(`{}`), said: "first_review_pending"},
		"the answer is not posted":   {calls: "true", posting: refused, code: 1, said: "review_starting"},
	} {
		t.Run(name, func(t *testing.T) {
			_, settingsPath, change := onTheHost(t)
			m := integration_test.NewModel(t, integration_test.Script{Answer: func(integration_test.Turn) inference.Response {
				return integration_test.Call("submit_answer", `{"text":"It reads plainly.","citations":[],"may_change_verdict":`+tc.calls+`}`)
			}})
			h := hostAnswering(t, map[string]answer{
				surfacev1.MethodInitialize: result(converses), surfacev1.MethodReadMessage: message("true", "false"), surfacev1.MethodAcknowledge: result(`{}`),
				surfacev1.MethodReadChange: result(`{"change":` + change + `,"description":"Name the amount","discussion":[` + asked + `],"answers":[]}`),
				surfacev1.MethodReadRecord: result(`{}`), surfacev1.MethodAnswer: tc.posting,
			})
			file := filepath.Join(t.TempDir(), "wanted")

			code, stderr := answerOnHost(t, settingsPath, m.Provider, h, "--review-wanted", file)

			assert.Equal(t, tc.code, code, stderr)
			assert.Equal(t, tc.said, h.sent("answer")[0]["answer"].(map[string]any)["next"])
			if tc.wanted {
				assert.FileExists(t, file)
			} else {
				assert.NoFileExists(t, file)
			}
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
