package adapter

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/rules/settings"
	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const secret = "ghs_s3cret-token"

func TestMasker_EveryValuePassedThroughIsMaskedAsUntrustedText(t *testing.T) {
	t.Setenv("TOKEN", secret+"\n")
	t.Setenv("PROXY", "http://p")
	m := newMasker([]string{"TOKEN", "PROXY", "UNSET"})
	inner := &surfacev1.NotPermitted{Message: "token " + secret + " lacks scope\x1b[2J\nsecond line"}

	err := m.err(fmt.Errorf("publish: %w", inner))

	assert.Equal(t, "auth [masked] via [masked]", m.text("auth "+secret+" via http://p"))
	assert.Equal(t, "publish: not permitted: token [masked] lacks scope\ufffd[2J second line", err.Error(), "one line, nothing that drives a terminal")
	var permitted *surfacev1.NotPermitted
	assert.ErrorAs(t, err, &permitted, "still what it was")
	assert.NoError(t, m.err(nil))
}

type forwarded struct {
	lines   []string
	dropped int
}

func forwarding(mask masker) (*forwarder, *forwarded) {
	got := &forwarded{}
	return &forwarder{
		mask:     mask,
		line:     func(text string) { got.lines = append(got.lines, text) },
		cutShort: func(dropped int) { got.dropped = dropped },
	}, got
}

func TestForwarder_EachLineIsMaskedAsUntrustedText(t *testing.T) {
	t.Setenv("TOKEN", secret)
	f, got := forwarding(newMasker([]string{"TOKEN"}))

	_, _ = f.Write([]byte("starting\r\nusing " + secret[:6]))
	_, _ = f.Write([]byte(secret[6:] + "\n\x1b]52;c;e30=\x07 clipboard\n\n"))
	_, _ = f.Write([]byte("last words"))
	f.flush()

	assert.Equal(t, []string{"starting", "using [masked]", "�]52;c;e30=� clipboard", "last words"}, got.lines,
		"a value split across writes is still masked, and blank lines are dropped")
}

func TestForwarder_AKeyOfSeveralLinesIsMaskedLineByLine(t *testing.T) {
	t.Setenv("KEY", "-----BEGIN KEY-----\r\n"+secret+"\r\nlastline\r\n-----END KEY-----\r\n")
	f, got := forwarding(newMasker([]string{"KEY"}))

	_, _ = f.Write([]byte("cannot read -----BEGIN KEY-----\n" + secret + "\nlastline\n"))
	f.flush()

	assert.Equal(t, []string{"cannot read [masked]", masked, masked}, got.lines)
	assert.NotContains(t, f.said(), secret)
}

func TestForwarder_ALinePastTheBoundIsCutAndTheRestDropped(t *testing.T) {
	t.Setenv("TOKEN", secret)
	f, got := forwarding(newMasker([]string{"TOKEN"}))

	_, _ = f.Write([]byte(strings.Repeat("é", maxLogLine/2+10)))
	_, _ = f.Write([]byte(secret + " more of the same line\nnext\n"))
	f.flush()

	require.Len(t, got.lines, 2)
	assert.True(t, strings.HasSuffix(got.lines[0], "…"))
	assert.LessOrEqual(t, len(got.lines[0]), maxLogLine+len("…"))
	assert.NotContains(t, strings.Join(got.lines, "\n"), secret[:6])
	assert.Equal(t, "next", got.lines[1])
}

func TestForwarder_WhatItPassesOnIsBoundedForTheWholeReview(t *testing.T) {
	f, got := forwarding(newMasker(nil))
	line := strings.Repeat("x", 1000) + "\n"

	for range maxLog/1000 + 10 {
		_, _ = f.Write([]byte(line))
	}
	_, _ = f.Write([]byte("the reason" + strings.Repeat(" ", 990) + "\n"))
	f.flush()

	assert.Len(t, got.lines, maxLog/1000)
	assert.Equal(t, 11*1000, got.dropped)
	assert.True(t, strings.HasSuffix(f.said(), "the reason"), "what it said last is kept all the same")
}

func TestPresent_OnlyTheListedVariablesAndNeverPanelsEnvironment(t *testing.T) {
	t.Setenv("TOKEN", secret)
	t.Setenv("OTHER", "x")
	t.Setenv("UNSET", "")
	require.NoError(t, os.Unsetenv("UNSET"))

	env := present([]string{"TOKEN", "UNSET"})
	none := present(nil)

	assert.Equal(t, []string{"TOKEN=" + secret}, env)
	assert.NotNil(t, none, "an empty environment, never Panel's own")
	assert.Empty(t, none)
}

func TestConnect_AnErrorIsMaskedAndStaysWhatItWas(t *testing.T) {
	conn := NewMockConn(t)
	conn.EXPECT().RoundTrip(mock.Anything, mock.MatchedBy(func(call *jsonrpc.Call) bool { return call.Method == surfacev1.MethodInitialize })).
		Return(json.RawMessage(`{"version":"1.0-draft","capabilities":{}}`), nil).Once()
	conn.EXPECT().RoundTrip(mock.Anything, mock.MatchedBy(func(call *jsonrpc.Call) bool { return call.Method == surfacev1.MethodReadChange })).
		Return(nil, &jsonrpc.Error{Code: surfacev1.CodeCouldNotRead, Message: "bad credentials " + secret, Data: json.RawMessage(`{"retryable":true}`)}).Once()
	t.Setenv("TOKEN", secret)
	calling, err := Connect(conn, settings.Surface{Command: []string{"/opt/panel-github"}, Environment: []string{"TOKEN"}, Timeout: time.Second}, logging.Nop())
	require.NoError(t, err)

	_, initErr := calling.Initialize(t.Context(), surfacev1.InitializeParams{Versions: []surfacev1.Version{surfacev1.Version1}, Repository: "acme/shop", Change: "42"})
	_, readErr := calling.ReadChange(t.Context())

	require.NoError(t, initErr)
	assert.Equal(t, "surface adapter: read_change: could not be read: bad credentials [masked]", readErr.Error())
	assert.True(t, surfacev1.Retryable(readErr), "masking keeps what the error is")
}

func TestStart_AClientThatCannotBeMadeFails(t *testing.T) {
	_, err := Start(t.Context(), helperSurface(t, "linger", 0), logging.Nop())

	assert.ErrorContains(t, err, "timeout must be positive")
}

// The test binary, run again as an adapter: it reports the environment it was
// given and answers each request until its input ends, or, lingering, does not
// exit when it does.
const helperMode = "PANEL_ADAPTER_HELPER"

func TestMain(m *testing.M) {
	switch os.Getenv(helperMode) {
	case "answer", "linger":
		helper(os.Getenv(helperMode) == "linger")
	case "refuse":
		fmt.Fprintf(os.Stderr, "reading settings\nno such option, given %s\n", os.Getenv("PANEL_ADAPTER_TOKEN"))
		os.Exit(2)
	}
	// The terminal adapter is given no variable to say so, so it is told by
	// an argument.
	if slices.Contains(os.Args, terminalHelper) {
		helperTerminal()
	}
	os.Exit(m.Run())
}

func helper(linger bool) {
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		var request struct {
			ID json.RawMessage `json:"id"`
		}
		_ = json.Unmarshal(scanner.Bytes(), &request)
		environment, _ := json.Marshal(os.Environ())
		fmt.Fprintf(os.Stdout, `{"jsonrpc":"2.0","id":%s,"result":{"environment":%s}}`+"\n", request.ID, environment)
	}
	if linger {
		time.Sleep(time.Minute)
	}
	os.Exit(0)
}

const terminalHelper = "--panel-terminal-helper"

// As the terminal adapter would: it says on standard error what it was given,
// and answers initialize.
func helperTerminal() {
	fmt.Fprintf(os.Stderr, "given %s\n", strings.Join(os.Environ(), " "))
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		var request struct {
			ID json.RawMessage `json:"id"`
		}
		_ = json.Unmarshal(scanner.Bytes(), &request)
		fmt.Fprintf(os.Stdout, `{"jsonrpc":"2.0","id":%s,"result":{"version":"1.0-draft","capabilities":{}}}`+"\n", request.ID)
	}
	os.Exit(0)
}

func helperSurface(t *testing.T, mode string, timeout time.Duration) settings.Surface {
	t.Helper()
	t.Setenv(helperMode, mode)
	t.Setenv("PANEL_ADAPTER_TOKEN", secret)
	t.Setenv("PANEL_NOT_PASSED", "kept from the adapter")
	executable, err := os.Executable()
	require.NoError(t, err)
	return settings.Surface{Command: []string{executable, "-test.run=^$"}, Environment: []string{helperMode, "PANEL_ADAPTER_TOKEN"}, Timeout: timeout}
}

func TestLaunch_TheAdapterGetsOnlyTheVariablesListed(t *testing.T) {
	surface := helperSurface(t, "answer", 5*time.Second)
	conn, err := launch(t.Context(), surface, newMasker(surface.Environment), logging.Nop())
	require.NoError(t, err)

	answer, err := conn.RoundTrip(t.Context(), &jsonrpc.Call{ID: json.RawMessage("1"), Method: "initialize", Params: json.RawMessage(`{}`)})
	require.NoError(t, err)
	require.NoError(t, conn.Close(t.Context()))

	var got struct{ Environment []string }
	require.NoError(t, json.Unmarshal(answer, &got))
	assert.ElementsMatch(t, []string{helperMode + "=answer", "PANEL_ADAPTER_TOKEN=" + secret}, got.Environment)
}

func TestStart_AnAdapterThatStopsBeforeItAnswersSaysWhy(t *testing.T) {
	calling, err := Start(t.Context(), helperSurface(t, "refuse", 5*time.Second), logging.Nop())
	require.NoError(t, err)

	_, err = calling.Initialize(t.Context(), surfacev1.InitializeParams{Versions: []surfacev1.Version{surfacev1.Version1}, Repository: "shop", Change: "c"})

	assert.ErrorIs(t, err, jsonrpc.ErrBroken)
	assert.ErrorContains(t, err, "the adapter stopped before it answered, and printed: reading settings no such option, given [masked]")
	assert.Error(t, calling.Close(t.Context()), "how it exited is still reported")
}

func TestForwarder_WhatItSaidLastIsKeptWithinABound(t *testing.T) {
	f, _ := forwarding(newMasker(nil))

	_, _ = f.Write([]byte(strings.Repeat("é", maxSaid) + "\nthe reason"))
	f.flush()

	assert.LessOrEqual(t, len(f.said()), maxSaid)
	assert.True(t, utf8.ValidString(f.said()))
	assert.True(t, strings.HasSuffix(f.said(), "the reason"))
}

func TestClose_AnAdapterThatDoesNotExitIsStopped(t *testing.T) {
	surface := helperSurface(t, "linger", 200*time.Millisecond)
	process, err := launch(t.Context(), surface, newMasker(surface.Environment), logging.Nop())
	require.NoError(t, err)
	started := time.Now()

	err = process.Close(t.Context())

	assert.Error(t, err)
	assert.Less(t, time.Since(started), 5*time.Second)
}

func TestStart_AProgramThatIsNotThereFails(t *testing.T) {
	_, err := Start(t.Context(), settings.Surface{Command: []string{"/nonexistent/panel-adapter"}, Timeout: time.Second}, logging.Nop())

	assert.ErrorContains(t, err, "adapter: starting /nonexistent/panel-adapter")
}

func TestStartTerminal_ItGetsOnlyATerminalsVariablesAndWritesToPanelsStandardError(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("PANEL_ADAPTER_TOKEN", secret)
	executable, err := os.Executable()
	require.NoError(t, err)
	var stderr bytes.Buffer

	calling, err := StartTerminal(t.Context(), []string{executable, "-test.run=^$", terminalHelper}, &stderr, logging.Nop())
	require.NoError(t, err)
	initialized, err := calling.Initialize(t.Context(), surfacev1.InitializeParams{Versions: []surfacev1.Version{surfacev1.Version1}, Repository: "shop", Change: "c"})
	require.NoError(t, err)
	require.NoError(t, calling.Close(t.Context()))

	assert.Equal(t, surfacev1.Version1, initialized.Version)
	assert.Contains(t, stderr.String(), "TERM=xterm-256color", "its words reach Panel's standard error as written")
	assert.NotContains(t, stderr.String(), "PANEL_ADAPTER_TOKEN", "nothing beyond what a terminal program reads")
}

func TestStartTerminal_AProgramThatIsNotThereFails(t *testing.T) {
	_, err := StartTerminal(t.Context(), []string{"/nonexistent/panel-terminal"}, &bytes.Buffer{}, logging.Nop())
	assert.ErrorContains(t, err, "adapter: starting /nonexistent/panel-terminal")
}

func TestPresent_AVariableLeftUnsetIsLeftOut(t *testing.T) {
	t.Setenv("PANEL_SET", "x")
	t.Setenv("PANEL_UNSET", "")
	require.NoError(t, os.Unsetenv("PANEL_UNSET"))

	assert.Equal(t, []string{"PANEL_SET=x"}, present([]string{"PANEL_SET", "PANEL_UNSET"}))
	assert.NotNil(t, present(nil), "an empty environment, never Panel's own")
}
