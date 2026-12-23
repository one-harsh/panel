package adapter

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/rules/settings"
	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const secret = "ghs_s3cret-token"

// The adapter's log is forwarded from a goroutine of its own, so the log is
// written from more than one at once.
type logBuffer struct {
	mu  sync.Mutex
	out bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.out.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.out.String()
}

func entries(t *testing.T, out *logBuffer) []map[string]any {
	t.Helper()
	var all []map[string]any
	scanner := bufio.NewScanner(strings.NewReader(out.String()))
	scanner.Buffer(nil, 1<<20)
	for scanner.Scan() {
		var entry map[string]any
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &entry), scanner.Text())
		all = append(all, entry)
	}
	return all
}

func capturing(t *testing.T) (*logging.Logger, *logBuffer) {
	t.Helper()
	out := &logBuffer{}
	logger, err := logging.New(logging.Config{Output: out, Level: "debug"})
	require.NoError(t, err)
	return logger, out
}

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

func forwarding(t *testing.T, names map[string]string) (*forwarder, *logBuffer) {
	t.Helper()
	logger, out := capturing(t)
	log := logger.Background()
	keys := make([]string, 0, len(names))
	for name, value := range names {
		t.Setenv(name, value)
		keys = append(keys, name)
	}
	return &forwarder{mask: newMasker(keys), log: log}, out
}

func lines(t *testing.T, out *logBuffer) []string {
	t.Helper()
	var logged []string
	for _, entry := range entries(t, out) {
		if entry["msg"] == "adapter log" {
			logged = append(logged, entry[logging.KeyLine].(string))
		}
	}
	return logged
}

func TestForwarder_EachLineIsLoggedAsMaskedUntrustedText(t *testing.T) {
	f, out := forwarding(t, map[string]string{"TOKEN": secret})

	_, _ = f.Write([]byte("starting\r\nusing " + secret[:6]))
	_, _ = f.Write([]byte(secret[6:] + "\n\x1b]52;c;e30=\x07 clipboard\n\n"))
	_, _ = f.Write([]byte("last words"))
	f.flush()

	assert.Equal(t, []string{"starting", "using [masked]", "�]52;c;e30=� clipboard", "last words"}, lines(t, out),
		"a value split across writes is still masked, and blank lines are dropped")
}

func TestForwarder_ALinePastTheBoundIsCutAndTheRestDropped(t *testing.T) {
	f, out := forwarding(t, map[string]string{"TOKEN": secret})

	_, _ = f.Write([]byte(strings.Repeat("é", maxLogLine/2+10)))
	_, _ = f.Write([]byte(secret + " more of the same line\nnext\n"))
	f.flush()

	logged := lines(t, out)
	require.Len(t, logged, 2)
	assert.True(t, strings.HasSuffix(logged[0], "…"))
	assert.LessOrEqual(t, len(logged[0]), maxLogLine+len("…"))
	assert.NotContains(t, strings.Join(logged, "\n"), secret[:6])
	assert.Equal(t, "next", logged[1])
}

func TestForwarder_ItsLogIsBoundedForTheWholeReview(t *testing.T) {
	f, out := forwarding(t, nil)
	line := strings.Repeat("x", 1000) + "\n"

	for range maxLog/1000 + 10 {
		_, _ = f.Write([]byte(line))
	}
	f.flush()

	all := entries(t, out)
	last := all[len(all)-1]
	assert.Equal(t, "adapter log cut short", last["msg"])
	assert.EqualValues(t, 10*1000, last[logging.KeyBytes])
	assert.Len(t, lines(t, out), maxLog/1000)
}

func TestPassed_OnlyTheListedVariablesAndNeverPanelsEnvironment(t *testing.T) {
	logger, out := capturing(t)
	t.Setenv("TOKEN", secret)
	t.Setenv("OTHER", "x")
	t.Setenv("UNSET", "")
	require.NoError(t, os.Unsetenv("UNSET"))

	env := passed([]string{"TOKEN", "UNSET"}, logger.Background())
	none := passed(nil, logger.Background())

	assert.Equal(t, []string{"TOKEN=" + secret}, env)
	assert.NotNil(t, none, "an empty environment, never Panel's own")
	assert.Empty(t, none)
	warned := entries(t, out)[0]
	assert.Equal(t, "a variable the adapter is given is not set", warned["msg"])
	assert.Equal(t, "UNSET", warned[logging.KeyVariable])
}

func TestConnect_EachCallIsLoggedAndEveryErrorMasked(t *testing.T) {
	conn := NewMockConn(t)
	conn.EXPECT().RoundTrip(mock.Anything, mock.MatchedBy(func(call *jsonrpc.Call) bool { return call.Method == surfacev1.MethodInitialize })).
		Return(json.RawMessage(`{"version":"1.0-draft","capabilities":{}}`), nil).Once()
	conn.EXPECT().RoundTrip(mock.Anything, mock.MatchedBy(func(call *jsonrpc.Call) bool { return call.Method == surfacev1.MethodReadChange })).
		Return(nil, &jsonrpc.Error{Code: surfacev1.CodeCouldNotRead, Message: "bad credentials " + secret, Data: json.RawMessage(`{"retryable":true}`)}).Once()
	logger, out := capturing(t)
	t.Setenv("TOKEN", secret)
	calling, err := Connect(conn, settings.Surface{Command: []string{"/opt/panel-github"}, Environment: []string{"TOKEN"}, Timeout: time.Second}, logger)
	require.NoError(t, err)
	ctx := logging.Bind(t.Context(), logging.Surface("github"))

	_, initErr := calling.Initialize(ctx, surfacev1.InitializeParams{Versions: []surfacev1.Version{surfacev1.Version1}, Repository: "acme/shop", Change: "42"})
	_, readErr := calling.ReadChange(ctx)

	require.NoError(t, initErr)
	assert.Equal(t, "surface adapter: read_change: could not be read: bad credentials [masked]", readErr.Error())
	assert.True(t, surfacev1.Retryable(readErr), "masking keeps what the error is")
	assert.NotContains(t, out.String(), secret)
	logged := entries(t, out)
	require.Len(t, logged, 2)
	assert.Equal(t, []any{"adapter answered", "initialize", "1", "github"}, []any{logged[0]["msg"], logged[0][logging.KeyMethod], logged[0][logging.KeyRequest], logged[0][logging.KeySurface]})
	assert.Equal(t, []any{"adapter call failed", "read_change", "2"}, []any{logged[1]["msg"], logged[1][logging.KeyMethod], logged[1][logging.KeyRequest]})
}

func TestStart_AClientThatCannotBeMadeLeavesNoAdapterRunning(t *testing.T) {
	logger, out := capturing(t)

	_, err := Start(t.Context(), helperSurface(t, "linger", 0), logger)

	assert.ErrorContains(t, err, "timeout must be positive")
	var ended []any
	for _, entry := range entries(t, out) {
		if strings.HasPrefix(entry["msg"].(string), "adapter exited") {
			ended = append(ended, entry["msg"])
		}
	}
	assert.Len(t, ended, 1, "the adapter it started is waited on before the error is returned")
}

// The test binary, run again as an adapter: it reports the environment it was
// given, logs to standard error, and answers each request until its input
// ends, or, lingering, does not exit when it does.
const helperMode = "PANEL_ADAPTER_HELPER"

func TestMain(m *testing.M) {
	switch os.Getenv(helperMode) {
	case "answer", "linger":
		helper(os.Getenv(helperMode) == "linger")
	}
	// The terminal adapter is given no variable to say so, so it is told by
	// an argument.
	if slices.Contains(os.Args, terminalHelper) {
		helperTerminal()
	}
	os.Exit(m.Run())
}

func helper(linger bool) {
	fmt.Fprintf(os.Stderr, "starting with %s\n", os.Getenv("PANEL_ADAPTER_TOKEN"))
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

func TestLaunch_TheAdapterGetsOnlyTheVariablesListedAndItsLogIsMasked(t *testing.T) {
	logger, out := capturing(t)
	surface := helperSurface(t, "answer", 5*time.Second)
	conn, err := launch(t.Context(), surface, newMasker(surface.Environment), logger)
	require.NoError(t, err)

	answer, err := conn.RoundTrip(t.Context(), &jsonrpc.Call{ID: json.RawMessage("1"), Method: "initialize", Params: json.RawMessage(`{}`)})
	require.NoError(t, err)
	require.NoError(t, conn.Close(t.Context()))

	var got struct{ Environment []string }
	require.NoError(t, json.Unmarshal(answer, &got))
	assert.ElementsMatch(t, []string{helperMode + "=answer", "PANEL_ADAPTER_TOKEN=" + secret}, got.Environment)
	assert.NotContains(t, out.String(), secret)
	assert.Contains(t, lines(t, out), "starting with [masked]")
}

func TestClose_AnAdapterThatDoesNotExitIsStopped(t *testing.T) {
	logger, out := capturing(t)
	surface := helperSurface(t, "linger", 200*time.Millisecond)
	process, err := launch(t.Context(), surface, newMasker(surface.Environment), logger)
	require.NoError(t, err)
	started := time.Now()

	err = process.Close(t.Context())

	assert.Error(t, err)
	assert.Less(t, time.Since(started), 5*time.Second)
	assert.Contains(t, out.String(), "adapter did not exit in time; stopping it")
}

func TestStart_AProgramThatIsNotThereFails(t *testing.T) {
	_, err := Start(t.Context(), settings.Surface{Command: []string{"/nonexistent/panel-adapter"}, Timeout: time.Second}, logging.Nop())

	assert.ErrorContains(t, err, "adapter: starting /nonexistent/panel-adapter")
}

func TestStartTerminal_ItGetsOnlyATerminalsVariablesAndWritesToPanelsStandardError(t *testing.T) {
	logger, out := capturing(t)
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("PANEL_ADAPTER_TOKEN", secret)
	executable, err := os.Executable()
	require.NoError(t, err)
	var stderr logBuffer

	calling, err := StartTerminal(t.Context(), []string{executable, "-test.run=^$", terminalHelper}, &stderr, logger)
	require.NoError(t, err)
	initialized, err := calling.Initialize(t.Context(), surfacev1.InitializeParams{Versions: []surfacev1.Version{surfacev1.Version1}, Repository: "shop", Change: "c"})
	require.NoError(t, err)
	require.NoError(t, calling.Close(t.Context()))

	assert.Equal(t, surfacev1.Version1, initialized.Version)
	assert.Contains(t, stderr.String(), "TERM=xterm-256color", "its words reach Panel's standard error as written")
	assert.NotContains(t, stderr.String(), "PANEL_ADAPTER_TOKEN", "nothing beyond what a terminal program reads")
	assert.Empty(t, lines(t, out), "nothing it writes goes through Panel's log")
}

func TestStartTerminal_AProgramThatIsNotThereFails(t *testing.T) {
	_, err := StartTerminal(t.Context(), []string{"/nonexistent/panel-terminal"}, &logBuffer{}, logging.Nop())
	assert.ErrorContains(t, err, "adapter: starting /nonexistent/panel-terminal")
}

func TestPresent_AVariableLeftUnsetIsLeftOut(t *testing.T) {
	t.Setenv("PANEL_SET", "x")
	t.Setenv("PANEL_UNSET", "")
	require.NoError(t, os.Unsetenv("PANEL_UNSET"))

	assert.Equal(t, []string{"PANEL_SET=x"}, present([]string{"PANEL_SET", "PANEL_UNSET"}))
	assert.NotNil(t, present(nil), "an empty environment, never Panel's own")
}
