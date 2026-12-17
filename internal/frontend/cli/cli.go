// Package cli is the command-line front end: it identifies a change from local
// revisions, starts its review, and hands the artifact to the Herald. Nothing
// below it knows a review was started from a command line.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/one-harsh/panel/internal/convener"
	"github.com/one-harsh/panel/internal/gate"
	"github.com/one-harsh/panel/internal/herald"
	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/inference/messages"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules/settings"
	"github.com/one-harsh/panel/internal/surface"
	"github.com/one-harsh/panel/internal/surface/markdown"
	"github.com/one-harsh/panel/internal/surface/terminal"
)

const (
	exitReviewed = 0
	exitNotDone  = 1
	exitMisuse   = 2
)

const exitStatus = "Exit status: 0 when a review was recorded, whatever its verdict; 1 when nothing was reviewed; " +
	"2 when the command was misused."

// Builds the provider and the surface once the operator's settings are known.
// Run passes the one that reads them; a caller with its own, such as a
// scenario with a mocked provider and surface, passes it to RunWith.
type Wire func(operator settings.Settings, stdout io.Writer, logger *logging.Logger) (inference.Provider, surface.Surface)

func Run(version string, args []string, stdout, stderr io.Writer) int {
	return RunWith(version, args, stdout, stderr, wire)
}

func wire(operator settings.Settings, stdout io.Writer, logger *logging.Logger) (inference.Provider, surface.Surface) {
	declared := operator.Providers[operator.Model.Provider]
	provider := messages.New(messages.NewSender(messages.Config{BaseURL: declared.BaseURL, APIKey: declared.Credential.Reveal()}), logger)
	return provider, terminal.New(stdout, isTerminal(stdout))
}

func RunWith(version string, args []string, stdout, stderr io.Writer, build Wire) int {
	flags := flag.NewFlagSet("panel", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "usage: panel review [flags] [head]\n       panel --version")
		fmt.Fprintln(stderr, "\n"+exitStatus)
	}
	showVersion := flags.Bool("version", false, "print the version and exit")
	if err := flags.Parse(args); err != nil {
		return exitFor(err)
	}
	switch {
	case *showVersion:
		fmt.Fprintf(stdout, "panel %s\n", version)
		return exitReviewed
	case flags.NArg() == 0:
		fmt.Fprintln(stderr, "panel: no command given; try panel review")
		return exitMisuse
	case flags.Arg(0) != "review":
		fmt.Fprintf(stderr, "panel: %q is not a command; try panel review\n", flags.Arg(0))
		return exitMisuse
	}
	return reviewCommand(version, flags.Args()[1:], stdout, stderr, build)
}

func reviewCommand(version string, args []string, stdout, stderr io.Writer, build Wire) int {
	flags := flag.NewFlagSet("panel review", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "usage: panel review [flags] [head]")
		flags.PrintDefaults()
		fmt.Fprintln(stderr, "\n"+exitStatus)
	}
	var o options
	flags.StringVar(&o.target, "target", "main", "the branch the change is reviewed against")
	flags.BoolVar(&o.staged, "staged", false, "review what is staged too, as if it were committed")
	flags.StringVar(&o.description, "description", "", "a file describing the change; the branch's commit messages otherwise")
	flags.StringVar(&o.artifact, "artifact", "", "a file to write the review's artifact to, as JSON")
	flags.StringVar(&o.report, "report", "", "a file to write the review to, as Markdown")
	settingsPath := flags.String("settings", "", "the operator's settings file; "+settings.PathEnv+" otherwise")
	level := flags.String("log-level", "warn", "the least severe log line written to stderr")
	if err := flags.Parse(args); err != nil {
		return exitFor(err)
	}
	switch flags.NArg() {
	case 0:
		o.head = "HEAD"
	case 1:
		o.head = flags.Arg(0)
	default:
		flags.Usage()
		// Flags stop at the first argument that is not one, so a flag written
		// after the head reads as a second head; saying so names the mistake.
		if extra := flags.Arg(1); strings.HasPrefix(extra, "-") {
			fmt.Fprintf(stderr, "panel: flags go before the head, so %q was read as a second head\n", extra)
		} else {
			fmt.Fprintln(stderr, "panel: review one head at a time")
		}
		return exitMisuse
	}

	fail := func(code int, err error) int {
		fmt.Fprintf(stderr, "panel: %v\n", err)
		return code
	}
	logger, err := logging.New(logging.Config{Level: *level, Output: stderr, Version: version})
	if err != nil {
		return fail(exitMisuse, err)
	}
	path, err := settings.Locate(*settingsPath, settings.OS{})
	if err != nil {
		return fail(exitMisuse, err)
	}
	operator, err := settings.Load(path, settings.OS{})
	if err != nil {
		return fail(exitMisuse, err)
	}
	provider, publishTo := build(operator, stdout, logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	here, err := os.Getwd()
	if err != nil {
		return fail(exitNotDone, err)
	}
	top, err := repository.NewGit(here, repository.Exec{}, logger).Toplevel(ctx)
	if err != nil {
		return fail(exitNotDone, err)
	}
	git := repository.NewGit(top, repository.Exec{}, logger)
	settingsInRepository, err := within(top, path)
	if err != nil {
		return fail(exitNotDone, err)
	}
	p, err := prepare(ctx, git, git, top, o, stderr)
	switch {
	case errors.As(err, &misuse{}):
		return fail(exitMisuse, err)
	case err != nil:
		return fail(exitNotDone, err)
	}

	transcript, path, err := openTranscript(operator, p.request.Change.Standing.Head, time.Now())
	if err != nil {
		return fail(exitNotDone, err)
	}
	if transcript != nil {
		defer func() { _ = transcript.Close() }()
	}
	var recorded persona.Transcript
	if transcript != nil {
		recorded = transcript
	}
	reviewer := convener.New(persona.NewRunner(provider, recorded, logger), gate.Gate{}, git, operator.Model, operator.Budget, operator.Providers[operator.Model.Provider].CacheLifetime, operator.Rules, settingsInRepository, logger)
	artifact, err := reviewer.Review(ctx, p.request)
	if err != nil {
		return fail(exitNotDone, err)
	}
	var publishers []Publisher
	if o.report != "" {
		publishers = append(publishers, herald.New(markdown.New(reportFile{o.report}), operator.Trailer, logger))
	}
	publishers = append(publishers, herald.New(publishTo, operator.Trailer, logger))
	if err := finish(ctx, git, publishers, artifact, p, o, path, stdout); err != nil {
		return fail(exitNotDone, err)
	}
	return exitReviewed
}

func within(top, file string) (string, error) {
	// A linked directory can name the same place two ways.
	resolvedTop, err := filepath.EvalSymlinks(top)
	if err != nil {
		return "", err
	}
	absolute, err := filepath.Abs(file)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(resolvedTop, resolved)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", nil
	}
	return filepath.ToSlash(rel), nil
}

// A transcript holds the code under review, so it is written only where the
// operator said, readable by its owner alone.
func openTranscript(operator settings.Settings, head review.Revision, started time.Time) (*persona.TranscriptFile, string, error) {
	if operator.Transcripts == nil {
		return nil, "", nil
	}
	if err := os.MkdirAll(operator.Transcripts.Directory, 0o700); err != nil {
		return nil, "", err
	}
	path := filepath.Join(operator.Transcripts.Directory, transcriptName(started, head))
	file, err := persona.CreateTranscriptFile(path)
	if err != nil {
		return nil, "", err
	}
	return file, path, nil
}

// Asking for help is not a mistake.
func exitFor(parsing error) int {
	if errors.Is(parsing, flag.ErrHelp) {
		return exitReviewed
	}
	return exitMisuse
}

func isTerminal(out io.Writer) bool {
	file, ok := out.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
