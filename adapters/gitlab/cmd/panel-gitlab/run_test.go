package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const token = "glpat-atokenthatmustneverleak"

func tokenFile(t *testing.T, held string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(path, []byte(held), 0o600))
	return "[file:" + path + "]"
}

func pathIn(at string) string {
	return strings.TrimSuffix(strings.TrimPrefix(at, "[file:"), "]")
}

func TestRun_MisuseIsSaidOnceAndNeverQuotesACredential(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		says string
	}{
		"a flag it does not know":        {[]string{"--key=" + token}, "-key"},
		"the token as the flag's value":  {[]string{"--token", token}, "--token: it must be"},
		"the token as an argument":       {[]string{token}, "flags alone"},
		"no token":                       {nil, "--token is required"},
		"a token file that is not there": {[]string{"--token", "[file:" + filepath.Join(t.TempDir(), "absent") + "]"}, "absent"},
		"an empty token file":            {[]string{"--token", tokenFile(t, "\n")}, "--token: the file "},
		"more than a token in it":        {[]string{"--token", tokenFile(t, "TOKEN="+token+"\nother")}, "--token: it does not hold"},
		"an instance in the clear":       {[]string{"--token", tokenFile(t, token), "--base-url", "http://gitlab.example.com"}, "--base-url: "},
		"an event without its project":   {[]string{"--token", tokenFile(t, token), "--event", "payload.json"}, "--event and --project go together"},
		"a credential in the instance":   {[]string{"--token", tokenFile(t, token), "--base-url", "https://panel:" + token + "@gitlab.example.com"}, "--base-url: "},
	} {
		t.Run(name, func(t *testing.T) {
			var errOut strings.Builder

			exit := run(context.Background(), tc.args, strings.NewReader(""), io.Discard, &errOut, NewMockRoundTripper(t))

			assert.Equal(t, exitMisuse, exit)
			assert.Contains(t, errOut.String(), tc.says)
			assert.Equal(t, 1, strings.Count(errOut.String(), "\n"), errOut.String())
			assert.NotContains(t, errOut.String(), token)
		})
	}
}

func TestRun_TheTokenFileIsDeletedOnceReadWhateverItHolds(t *testing.T) {
	for _, held := range []string{token + "\n", "not one token"} {
		at := tokenFile(t, held)

		run(context.Background(), []string{"--token", at}, strings.NewReader(""), io.Discard, io.Discard, NewMockRoundTripper(t))

		assert.NoFileExists(t, pathIn(at))
	}
}

func TestReadToken_ReadsAVariable(t *testing.T) {
	t.Setenv("PANEL_TEST_TOKEN", token)

	held, err := readToken("[env:PANEL_TEST_TOKEN]")

	require.NoError(t, err)
	assert.Equal(t, token, held)
}

func TestRun_AnotherMistakeLeavesTheTokenFile(t *testing.T) {
	for _, mistake := range [][]string{{"--base-url", "http://gitlab.example.com"}, {"--event", "payload.json"}, {"--unknown"}} {
		at := tokenFile(t, token)

		run(context.Background(), append([]string{"--token", at}, mistake...), strings.NewReader(""), io.Discard, io.Discard, NewMockRoundTripper(t))

		assert.FileExists(t, pathIn(at))
	}
}

func TestRun_HelpIsNoMisuse(t *testing.T) {
	var errOut strings.Builder

	exit := run(context.Background(), []string{"--help"}, strings.NewReader(""), io.Discard, &errOut, NewMockRoundTripper(t))

	assert.Equal(t, 0, exit)
	assert.Contains(t, errOut.String(), "-base-url")
	assert.Contains(t, errOut.String(), "A finding may quote them", "taking in confidential issues is the operator's informed choice")
	assert.Contains(t, errOut.String(), "-token")
}

func TestRun_ASessionThatEndsAtOnceExitsCleanlyAndAsksGitLabNothing(t *testing.T) {
	var errOut strings.Builder

	exit := run(context.Background(), []string{"--token", tokenFile(t, token)}, strings.NewReader(""), io.Discard, &errOut, NewMockRoundTripper(t))

	assert.Equal(t, 0, exit)
	assert.Empty(t, errOut.String())
}

func TestRun_AnInputThatBreaksFailsWithItsReason(t *testing.T) {
	var errOut strings.Builder

	exit := run(context.Background(), []string{"--token", tokenFile(t, token)}, iotest.ErrReader(errors.New("pipe broke")), io.Discard, &errOut, NewMockRoundTripper(t))

	assert.Equal(t, exitFailed, exit)
	assert.Contains(t, errOut.String(), "pipe broke")
}

func TestRun_ReachesTheInstanceNamedAndGitLabsOwnOtherwise(t *testing.T) {
	for instance, args := range map[string][]string{
		"gitlab.com":              nil,
		"gitlab.example.com:8443": {"--base-url", "https://gitlab.example.com:8443/git"},
	} {
		base := NewMockRoundTripper(t)
		base.EXPECT().RoundTrip(mock.MatchedBy(func(r *http.Request) bool {
			return r.URL.Host == instance && r.Header.Get("PRIVATE-TOKEN") == token
		})).Return(nil, errors.New("unreachable")).Once()
		initialize := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"versions":["1.0-draft"],"repository":"acme/shop","change":"42"}}` + "\n"
		var out strings.Builder

		exit := run(context.Background(), append(args, "--token", tokenFile(t, token)), strings.NewReader(initialize), &out, io.Discard, base)

		assert.Equal(t, 0, exit, "a call that fails is answered, and the session ends as any other")
		assert.Contains(t, out.String(), "unreachable")
	}
}

func TestRun_AnEventThatAsksNoReviewPrintsNothingAndSucceeds(t *testing.T) {
	payload := filepath.Join(t.TempDir(), "payload.json")
	require.NoError(t, os.WriteFile(payload, []byte(`{"object_kind":"note"}`), 0o600))
	var out strings.Builder

	exit := run(context.Background(), []string{"--token", tokenFile(t, token), "--event", payload, "--project", "acme/shop"}, strings.NewReader(""), &out, io.Discard, NewMockRoundTripper(t))

	assert.Equal(t, 0, exit)
	assert.Empty(t, out.String())
}

func TestRun_AnEventThatAsksForAReviewPrintsItsMergeRequestAlone(t *testing.T) {
	payload := filepath.Join(t.TempDir(), "payload.json")
	require.NoError(t, os.WriteFile(payload, []byte(`{"object_kind":"merge_request","user":{"id":7,"username":"ann"},"project":{"path_with_namespace":"acme/shop"},
		"object_attributes":{"iid":42,"action":"open","state":"opened","last_commit":{"id":"9f2c"}}}`), 0o600))
	base := NewMockRoundTripper(t)
	for path, body := range map[string]string{
		"/api/v4/users/7":                              `{"id":7,"bot":false}`,
		"/api/v4/projects/acme/shop/members/all/7":     `{"id":7,"access_level":30}`,
		"/api/v4/projects/acme/shop/merge_requests/42": `{"iid":42,"project_id":5,"state":"opened","sha":"9f2c"}`,
	} {
		base.EXPECT().RoundTrip(mock.MatchedBy(func(r *http.Request) bool { return r.URL.Path == path })).
			Return(&http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil).Once()
	}
	var out strings.Builder

	exit := run(context.Background(), []string{"--token", tokenFile(t, token), "--event", payload, "--project", "acme/shop"}, strings.NewReader(""), &out, io.Discard, base)

	assert.Equal(t, 0, exit)
	assert.Equal(t, "42\n", out.String(), "a pipeline takes all of it as the number")
}

func TestRun_AnEventThatCannotBeReadFails(t *testing.T) {
	exit := run(context.Background(), []string{"--token", tokenFile(t, token), "--event", filepath.Join(t.TempDir(), "absent"), "--project", "acme/shop"}, strings.NewReader(""), io.Discard, io.Discard, NewMockRoundTripper(t))

	assert.Equal(t, exitFailed, exit)
}
