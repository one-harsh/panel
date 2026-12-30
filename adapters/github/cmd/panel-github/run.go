package main

import (
	"context"
	"crypto/rsa"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/one-harsh/panel/adapters/github/internal/adapter"
	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/protocol/credential"
	"github.com/one-harsh/panel/protocol/surface/v1/server"
)

const (
	exitFailed = 1
	exitMisuse = 2

	revokeTimeout = 10 * time.Second
)

type given struct {
	api   string
	appID int64
	key   credential.Reference
}

func run(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer, base http.RoundTripper) int {
	g, err := parse(args, errOut)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return 0
	case err != nil:
		fmt.Fprintln(errOut, "panel-github:", err)
		return exitMisuse
	}
	key, err := readKey(g.key)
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
		g          given
		appID, key string
	)
	flags := flag.NewFlagSet("panel-github", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&appID, "app-id", "", "the GitHub App's id")
	flags.StringVar(&key, "key", "", "where the App's private key is, PEM-encoded: [env:NAME], or [file:/absolute/path], a file deleted once read")
	flags.StringVar(&g.api, "api-url", "https://api.github.com", "GitHub's API, or a GitHub Enterprise Server's, such as https://github.example.com/api/v3")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(errOut)
			flags.Usage()
		}
		return given{}, err
	}
	if flags.NArg() > 0 {
		return given{}, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	for _, required := range []struct{ name, value string }{{"app-id", appID}, {"key", key}} {
		if required.value == "" {
			return given{}, fmt.Errorf("--%s is required", required.name)
		}
	}
	id, err := strconv.ParseInt(appID, 10, 64)
	if err != nil || id <= 0 {
		return given{}, fmt.Errorf("--app-id is %q, and a GitHub App's id is a positive number", appID)
	}
	g.appID = id
	if _, err := github.ParseAPI(g.api); err != nil {
		return given{}, fmt.Errorf("--api-url: %w", err)
	}
	if g.key, err = credential.Parse(key); err != nil {
		return given{}, fmt.Errorf("--key: %w", err)
	}
	return g, nil
}

func readKey(from credential.Reference) (*rsa.PrivateKey, error) {
	held, err := from.Take()
	if err != nil {
		return nil, fmt.Errorf("--key: %w", err)
	}
	key, err := github.ParseKey([]byte(held))
	if err != nil {
		return nil, fmt.Errorf("--key: %w", err)
	}
	return key, nil
}
