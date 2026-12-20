package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"

	"github.com/one-harsh/panel/adapters/terminal/internal/adapter"
	"github.com/one-harsh/panel/adapters/terminal/internal/report"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
	"github.com/one-harsh/panel/protocol/surface/v1/server"
)

// The protocol's own pattern for a revision, so a malformed one is refused
// before a session starts rather than failing it midway.
var commitID = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

const (
	exitFailed = 1
	exitMisuse = 2
)

type flagError struct{ error }

func (e flagError) Unwrap() error { return e.error }

func run(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) int {
	given, err := parse(args, errOut)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return 0
	case errors.As(err, new(flagError)):
		// The flag package has said what was wrong, with the usage after it.
		return exitMisuse
	case err != nil:
		fmt.Fprintln(errOut, "panel-terminal:", err)
		return exitMisuse
	}
	if err := server.Serve(ctx, in, out, adapter.New(given, report.Layout{})); err != nil {
		fmt.Fprintln(errOut, "panel-terminal:", err)
		return exitFailed
	}
	return 0
}

func parse(args []string, errOut io.Writer) (adapter.Given, error) {
	var (
		given                  adapter.Given
		head, base, background string
	)
	flags := flag.NewFlagSet("panel-terminal", flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.StringVar(&given.Change.Repository, "repository", "", "the repository's name")
	flags.StringVar(&head, "head", "", "the commit reviewed")
	flags.StringVar(&base, "merge-base", "", "the head's merge base with the target")
	flags.StringVar(&given.Change.Target, "target", "", "the branch the change is reviewed against")
	flags.StringVar(&given.Description, "description", "", "a file describing the change")
	flags.StringVar(&given.Out, "out", "", "a file to lay the review out in")
	flags.BoolVar(&given.Terminal, "terminal", false, "lay the review out styled for a terminal")
	flags.IntVar(&given.Width, "width", 100, "the columns the review is wrapped to")
	flags.StringVar(&background, "background", "dark", "with --terminal, the terminal's background: light or dark")
	flags.StringVar(&given.Report, "report", "", "a file to write the review to, as Markdown")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return adapter.Given{}, err
		}
		return adapter.Given{}, flagError{err}
	}
	if flags.NArg() > 0 {
		return adapter.Given{}, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	given.Change.Head, given.Change.MergeBase = surfacev1.Revision(head), surfacev1.Revision(base)
	for _, required := range []struct{ name, value string }{
		{"repository", given.Change.Repository}, {"head", head}, {"merge-base", base},
		{"target", given.Change.Target}, {"description", given.Description}, {"out", given.Out},
	} {
		if required.value == "" {
			return adapter.Given{}, fmt.Errorf("--%s is required", required.name)
		}
	}
	for _, revision := range []struct{ name, value string }{{"head", head}, {"merge-base", base}} {
		if !commitID.MatchString(revision.value) {
			return adapter.Given{}, fmt.Errorf("--%s is %q, and the protocol takes a full commit id", revision.name, revision.value)
		}
	}
	if given.Width <= 0 {
		return adapter.Given{}, fmt.Errorf("--width is %d, and a review needs at least one column", given.Width)
	}
	switch background {
	case "dark":
		given.Dark = true
	case "light":
	default:
		return adapter.Given{}, fmt.Errorf("--background is %q, and a terminal's background is light or dark", background)
	}
	return given, nil
}
