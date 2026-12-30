package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/one-harsh/panel/adapters/gitlab/internal/adapter"
	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	"github.com/one-harsh/panel/protocol/credential"
	"github.com/one-harsh/panel/protocol/surface/v1/server"
)

const (
	exitFailed = 1
	exitMisuse = 2
)

func run(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer, base http.RoundTripper) int {
	host, options, event, err := reach(args, errOut, base)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintln(errOut, "panel-gitlab:", err)
		return exitMisuse
	}
	if event.file != "" {
		return checkEvent(ctx, adapter.New(host, errOut, options), event, out, errOut)
	}
	if err := server.Serve(ctx, in, out, adapter.New(host, errOut, options)); err != nil {
		fmt.Fprintln(errOut, "panel-gitlab:", err)
		return exitFailed
	}
	return 0
}

type eventCheck struct {
	file    string
	project string
}

// Prints the merge request to review, or nothing when the event asks for no review.
func checkEvent(ctx context.Context, a *adapter.Adapter, event eventCheck, out, errOut io.Writer) int {
	payload, err := os.ReadFile(event.file)
	iid := 0
	if err == nil {
		iid, err = a.AsksReview(ctx, payload, event.project)
	}
	if err != nil {
		fmt.Fprintln(errOut, "panel-gitlab:", err)
		return exitFailed
	}
	if iid > 0 {
		fmt.Fprintln(out, iid)
	}
	return 0
}

func reach(args []string, errOut io.Writer, base http.RoundTripper) (*gitlab.Client, adapter.Options, eventCheck, error) {
	flags := flag.NewFlagSet("panel-gitlab", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	tokenAt := flags.String("token", "", "where the access token of the user Panel acts as is: [env:NAME], or [file:/absolute/path], a file deleted once read")
	baseURL := flags.String("base-url", "https://gitlab.com", "the GitLab instance, such as https://gitlab.example.com")
	var options adapter.Options
	var event eventCheck
	flags.StringVar(&event.file, "event", "", "instead of serving, read a webhook's payload from this file and print the merge request it asks to review, if any")
	flags.StringVar(&event.project, "project", "", "with --event, the project whose pipeline runs, such as group/project")
	flags.BoolVar(&options.IncludeConfidential, "include-confidential", false, "also read what some readers of the merge request cannot see: internal comments,\n"+
		"and issues that are confidential, in another project, or limited to the project's members.\n"+
		"A finding may quote them, and everyone who can read the merge request sees it.\n"+
		"Panel's record there also holds the full text of the issues")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(errOut)
			flags.Usage()
		}
		return nil, adapter.Options{}, eventCheck{}, err
	}
	// The argument is not quoted, because it could be the token.
	if flags.NArg() > 0 {
		return nil, adapter.Options{}, eventCheck{}, errors.New("it takes flags alone, and was given another argument")
	}
	if (event.file == "") != (event.project == "") {
		return nil, adapter.Options{}, eventCheck{}, errors.New("--event and --project go together")
	}
	if *tokenAt == "" {
		return nil, adapter.Options{}, eventCheck{}, errors.New("--token is required")
	}
	if _, err := gitlab.ParseInstance(*baseURL); err != nil {
		return nil, adapter.Options{}, eventCheck{}, fmt.Errorf("--base-url: %w", err)
	}
	token, err := readToken(*tokenAt)
	if err != nil {
		return nil, adapter.Options{}, eventCheck{}, fmt.Errorf("--token: %w", err)
	}
	host, err := gitlab.New(base, errOut, gitlab.Options{BaseURL: *baseURL, Token: token})
	if err != nil {
		return nil, adapter.Options{}, eventCheck{}, fmt.Errorf("--base-url: %w", err)
	}
	return host, options, event, nil
}

func readToken(at string) (string, error) {
	from, err := credential.Parse(at)
	if err != nil {
		return "", err
	}
	token, err := from.Take()
	if err != nil {
		return "", err
	}
	if strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return "", errors.New("it does not hold one access token and nothing else")
	}
	return token, nil
}
