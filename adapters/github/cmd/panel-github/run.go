package main

import (
	"context"
	"crypto/rsa"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/one-harsh/panel/adapters/github/internal/adapter"
	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/protocol/surface/v1/server"
)

const (
	exitFailed = 1
	exitMisuse = 2

	revokeTimeout = 10 * time.Second
)

type flagError struct{ error }

func (e flagError) Unwrap() error { return e.error }

type given struct {
	api     string
	appID   int64
	keyFile string
}

func run(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer, base http.RoundTripper) int {
	g, err := parse(args, errOut)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return 0
	case errors.As(err, new(flagError)):
		// The flag package has said what was wrong, with the usage after it.
		return exitMisuse
	case err != nil:
		fmt.Fprintln(errOut, "panel-github:", err)
		return exitMisuse
	}
	key, err := readKey(g.keyFile)
	if err != nil {
		fmt.Fprintln(errOut, "panel-github:", err)
		return exitMisuse
	}
	host, err := github.New(base, errOut, github.Options{API: g.api, AppID: g.appID, Key: key})
	if err != nil {
		fmt.Fprintln(errOut, "panel-github:", err)
		return exitMisuse
	}
	served := server.Serve(ctx, in, out, adapter.New(host, errOut))
	revoking, cancel := context.WithTimeout(context.WithoutCancel(ctx), revokeTimeout)
	defer cancel()
	if err := host.Revoke(revoking); err != nil {
		fmt.Fprintln(errOut, "panel-github: revoking the installation token:", err)
	}
	if served != nil {
		fmt.Fprintln(errOut, "panel-github:", served)
		return exitFailed
	}
	return 0
}

func parse(args []string, errOut io.Writer) (given, error) {
	var (
		g     given
		appID string
	)
	flags := flag.NewFlagSet("panel-github", flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.StringVar(&appID, "app-id", "", "the GitHub App's id")
	flags.StringVar(&g.keyFile, "key-file", "", "a file holding the App's private key, PEM-encoded")
	flags.StringVar(&g.api, "api-url", "https://api.github.com", "GitHub's API, or a GitHub Enterprise Server's, such as https://github.example.com/api/v3")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return given{}, err
		}
		return given{}, flagError{err}
	}
	if flags.NArg() > 0 {
		return given{}, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	for _, required := range []struct{ name, value string }{{"app-id", appID}, {"key-file", g.keyFile}} {
		if required.value == "" {
			return given{}, fmt.Errorf("--%s is required", required.name)
		}
	}
	id, err := strconv.ParseInt(appID, 10, 64)
	if err != nil || id <= 0 {
		return given{}, fmt.Errorf("--app-id is %q, and a GitHub App's id is a positive number", appID)
	}
	g.appID = id
	return g, nil
}

// The guide has a key file read once and then deleted, so no later program
// running as the same user finds it.
// TODO: the guide's other route, a key passed through a variable, after
// which the adapter restarts itself without the variable.
func readKey(path string) (*rsa.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("--key-file: %w", err)
	}
	defer clear(data)
	if err := os.Remove(path); err != nil {
		return nil, fmt.Errorf("--key-file: deleting it once read: %w", err)
	}
	key, err := github.ParseKey(data)
	if err != nil {
		return nil, fmt.Errorf("--key-file: %w", err)
	}
	return key, nil
}
