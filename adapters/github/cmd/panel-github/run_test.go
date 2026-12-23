package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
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

func keyFile(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "app.pem")
	require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0o600))
	return path
}

func TestParse_GitHubsOwnAPIUnlessToldOtherwise(t *testing.T) {
	g, err := parse([]string{"--app-id", "42", "--key-file", "k"}, io.Discard)

	require.NoError(t, err)
	assert.Equal(t, given{api: "https://api.github.com", appID: 42, keyFile: "k"}, g)

	g, err = parse([]string{"--app-id", "42", "--key-file", "k", "--api-url", "https://github.example.com/api/v3"}, io.Discard)
	require.NoError(t, err)
	assert.Equal(t, "https://github.example.com/api/v3", g.api)
}

func TestParse_RefusesWhatItCannotUse(t *testing.T) {
	for args, want := range map[string]string{
		"--key-file k":                   "--app-id is required",
		"--app-id 42":                    "--key-file is required",
		"--app-id panel --key-file k":    "a positive number",
		"--app-id 0 --key-file k":        "a positive number",
		"--app-id 42 --key-file k extra": `unexpected argument "extra"`,
	} {
		_, err := parse(strings.Fields(args), io.Discard)
		assert.ErrorContains(t, err, want, args)
	}
}

func TestRun_MisuseIsSaidOnce(t *testing.T) {
	for name, args := range map[string][]string{
		"a flag it does not know": {"--unknown"},
		"a flag missing":          {"--app-id", "42"},
		"a key file missing":      {"--app-id", "42", "--key-file", filepath.Join(t.TempDir(), "absent.pem")},
		"an API in the clear":     {"--app-id", "42", "--key-file", keyFile(t), "--api-url", "http://github.example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			var errOut strings.Builder

			exit := run(context.Background(), args, strings.NewReader(""), io.Discard, &errOut, NewMockRoundTripper(t))

			assert.Equal(t, exitMisuse, exit)
			assert.LessOrEqual(t, strings.Count(errOut.String(), "panel-github: ")+strings.Count(errOut.String(), "flag provided but not defined"), 1, errOut.String())
		})
	}
}

func TestReadKey_DeletesTheKeyFileOnceRead(t *testing.T) {
	path := keyFile(t)

	key, err := readKey(path)

	require.NoError(t, err)
	assert.NotNil(t, key)
	assert.NoFileExists(t, path)
}

func TestReadKey_AKeyFileThatCannotBeDeletedIsRefusedWithoutTheKey(t *testing.T) {
	path := keyFile(t)
	held, err := os.ReadFile(path)
	require.NoError(t, err)
	dir := filepath.Dir(path)
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	_, err = readKey(path)

	require.ErrorContains(t, err, "deleting it once read")
	for _, line := range strings.Split(strings.TrimSpace(string(held)), "\n") {
		if !strings.HasPrefix(line, "-----") {
			assert.NotContains(t, err.Error(), line)
		}
	}
}

func TestRun_HelpIsNoMisuse(t *testing.T) {
	var errOut strings.Builder

	exit := run(context.Background(), []string{"--help"}, strings.NewReader(""), io.Discard, &errOut, NewMockRoundTripper(t))

	assert.Equal(t, 0, exit)
	assert.Contains(t, errOut.String(), "Usage")
}

func TestRun_ASessionThatEndsAtOnceExitsCleanly(t *testing.T) {
	var errOut strings.Builder

	exit := run(context.Background(), []string{"--app-id", "42", "--key-file", keyFile(t)}, strings.NewReader(""), io.Discard, &errOut, NewMockRoundTripper(t))

	assert.Equal(t, 0, exit, errOut.String())
}

func TestRun_AnInputThatBreaksFailsWithItsReason(t *testing.T) {
	var errOut strings.Builder

	exit := run(context.Background(), []string{"--app-id", "42", "--key-file", keyFile(t)}, iotest.ErrReader(errors.New("pipe broke")), io.Discard, &errOut, NewMockRoundTripper(t))

	assert.Equal(t, exitFailed, exit)
	assert.Contains(t, errOut.String(), "pipe broke")
}

type responder func(*http.Request) (*http.Response, error)

func answering(status int, body string) responder {
	return func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
}

func asking(method, path, credential string) any {
	return mock.MatchedBy(func(r *http.Request) bool {
		return r.Method == method && r.URL.Path == path && strings.HasPrefix(r.Header.Get("Authorization"), "Bearer "+credential)
	})
}

func TestRun_RevokesTheTokenAtExitAfterASessionThatMadeOne(t *testing.T) {
	const token = "ghs_installationtokenthatmustneverleak"
	base := NewMockRoundTripper(t)
	base.EXPECT().RoundTrip(asking(http.MethodGet, "/repos/acme/shop/installation", "ey")).RunAndReturn(answering(200, `{"id":7,"permissions":{"pull_requests":"write","contents":"read"}}`)).Once()
	base.EXPECT().RoundTrip(asking(http.MethodPost, "/app/installations/7/access_tokens", "ey")).RunAndReturn(answering(201, `{"token":"`+token+`"}`)).Once()
	base.EXPECT().RoundTrip(asking(http.MethodDelete, "/installation/token", token)).RunAndReturn(answering(204, "")).Once()
	// Whatever else initialize reads once the token is made is not this
	// test's concern: the token is revoked however the session went.
	base.EXPECT().RoundTrip(mock.Anything).RunAndReturn(answering(404, `{"message":"Not Found"}`)).Maybe()
	initialize := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"versions":["1.0-draft"],"repository":"acme/shop","change":"42"}}` + "\n"
	var out, errOut strings.Builder

	exit := run(context.Background(), []string{"--app-id", "42", "--key-file", keyFile(t)}, strings.NewReader(initialize), &out, &errOut, base)

	assert.Equal(t, 0, exit, errOut.String())
	assert.Contains(t, out.String(), `"id":1`)
	assert.Contains(t, errOut.String(), "DELETE api.github.com/installation/token: 204")
}
