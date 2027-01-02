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
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/one-harsh/panel/internal/convener"
	"github.com/one-harsh/panel/internal/gate"
	"github.com/one-harsh/panel/internal/herald"
	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/inference/messages"
	"github.com/one-harsh/panel/internal/inference/responses"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules/settings"
	"github.com/one-harsh/panel/internal/surface/adapter"
	"github.com/one-harsh/panel/protocol/credential"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
	"github.com/one-harsh/panel/protocol/surface/v1/client"
)

const (
	exitReviewed = 0
	exitNotDone  = 1
	exitMisuse   = 2
)

const exitStatus = "Exit status: 0 when a review was recorded, whatever its verdict, and published unless its change moved " +
	"while it was reviewed; 1 when nothing was reviewed, or publishing it failed; 2 when the command was misused."

// The outermost seams, built once the operator's settings are known: the
// persona runner, how the built-in terminal adapter is started with the
// arguments that hand it the change, and how a configured surface adapter is
// started. Run passes the one that reads the settings; a caller with its own,
// such as a scenario with a mocked provider and adapter, passes it to
// RunWith.
type Wiring struct {
	Runner       func(persona.Transcript) convener.Runner
	Terminal     Launcher
	Adapter      func(ctx context.Context, surface settings.Surface, logger *logging.Logger) (*client.Client, error)
	PublishRetry herald.Retry
}

type Wire func(operator settings.Settings, stderr io.Writer, logger *logging.Logger) (Wiring, error)

func Run(version string, args []string, stdout, stderr io.Writer) int {
	return RunWith(version, args, stdout, stderr, wire)
}

func wire(operator settings.Settings, stderr io.Writer, logger *logging.Logger) (Wiring, error) {
	wiring := Wiring{
		Terminal: besidePanel{executable: os.Executable, stderr: stderr}, Adapter: adapter.Start,
		// Long enough to outlast a host's rate limit, which GitLab.com clears
		// within a minute.
		PublishRetry: herald.Retry{Attempts: 3, Backoff: 20 * time.Second},
	}
	declared := operator.Providers[operator.Model.Provider]
	if declared.Companion != "" {
		program, err := locateCompanion(os.Executable, declared.Companion)
		if err != nil {
			return Wiring{}, err
		}
		wiring.Runner = func(recorded persona.Transcript) convener.Runner {
			return persona.Companion{Command: program, Logger: logger, Transcript: recorded}
		}
	} else {
		provider, err := NewProvider(declared, operator.Transcripts != nil, logger)
		if err != nil {
			return Wiring{}, misuse{err}
		}
		wiring.Runner = func(recorded persona.Transcript) convener.Runner {
			return persona.NewRunner(provider, recorded, logger)
		}
	}
	return wiring, nil
}

func locateCompanion(executable func() (string, error), companion string) (string, error) {
	name := "panel-" + companion
	program, err := locate(executable, runtime.GOOS, name)
	if err != nil {
		return "", fmt.Errorf("finding %s beside panel: %w", name, err)
	}
	if _, err := exec.LookPath(program); errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("there is no %s at %s: install it beside panel", name, program)
	} else if err != nil {
		return "", fmt.Errorf("%s at %s: %w", name, program, err)
	}
	return program, nil
}

// The provider for the API the settings name. Reasoning summaries are asked
// for only where transcripts keep them.
func NewProvider(declared settings.Provider, transcripts bool, logger *logging.Logger) (inference.Provider, error) {
	from, err := credential.Parse(declared.Credential)
	if err != nil {
		return nil, fmt.Errorf("the model provider's credential: %w", err)
	}
	key, err := from.Take()
	if err != nil {
		return nil, fmt.Errorf("the model provider's credential: %w", err)
	}
	if declared.API == settings.APIResponses {
		sender := responses.NewSender(responses.Config{BaseURL: declared.BaseURL, APIKey: key})
		return responses.New(sender, responses.Options{CacheLifetime: declared.CacheLifetime, Summaries: transcripts}, logger), nil
	}
	return messages.New(messages.NewSender(messages.Config{BaseURL: declared.BaseURL, APIKey: key}), logger), nil
}

func RunWith(version string, args []string, stdout, stderr io.Writer, build Wire) int {
	flags := flag.NewFlagSet("panel", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "usage: panel review [flags] [head]\n       panel answer [flags]\n       panel --version")
		fmt.Fprintln(stderr, "\n"+exitStatus)
	}
	showVersion := flags.Bool("version", false, "print the version and exit")
	if err := flags.Parse(args); err != nil {
		return exitForParsing(err)
	}
	switch {
	case *showVersion:
		fmt.Fprintf(stdout, "panel %s\n", version)
		return exitReviewed
	case flags.NArg() == 0:
		fmt.Fprintln(stderr, "panel: no command given; try panel review")
		return exitMisuse
	}
	switch rest := flags.Args()[1:]; flags.Arg(0) {
	case "review":
		return reviewCommand(version, rest, stdout, stderr, build)
	case "answer":
		return answerCommand(version, rest, stdout, stderr, build)
	}
	fmt.Fprintf(stderr, "panel: %q is not a command; try panel review\n", flags.Arg(0))
	return exitMisuse
}

type session struct {
	operator             settings.Settings
	wiring               Wiring
	git                  *repository.Git
	top                  string
	settingsInRepository string
	logger               *logging.Logger
}

// checked sees the settings before the wiring takes the credential: its file
// is deleted once read, so it is read only after everything else the operator
// gave has been checked.
func open(ctx context.Context, version string, o options, stderr io.Writer, build Wire, checked func(settings.Settings) error) (*session, error) {
	logger, err := logging.New(logging.Config{Level: o.logLevel, Output: stderr, Version: version})
	if err != nil {
		return nil, misuse{err}
	}
	path, err := settings.Locate(o.settings, settings.OS{})
	if err != nil {
		return nil, misuse{err}
	}
	operator, err := settings.Load(path, settings.OS{})
	if err != nil {
		return nil, misuse{err}
	}
	if err := checked(operator); err != nil {
		return nil, misuse{err}
	}
	here, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	top, err := repository.NewGit(here, repository.Exec{}, logger).Toplevel(ctx)
	if err != nil {
		return nil, err
	}
	settingsInRepository, err := within(top, path)
	if err != nil {
		return nil, err
	}
	wiring, err := build(operator, stderr, logger)
	if err != nil {
		return nil, err
	}
	return &session{operator: operator, wiring: wiring, git: repository.NewGit(top, repository.Exec{}, logger), top: top, settingsInRepository: settingsInRepository, logger: logger}, nil
}

func (s *session) convener(recorded persona.Transcript) *convener.Convener {
	provider := s.operator.Providers[s.operator.Model.Provider]
	return convener.New(convener.Config{
		Runner:               s.wiring.Runner(recorded),
		Gate:                 gate.Gate{},
		Reader:               s.git,
		Model:                s.operator.Model,
		Budget:               s.operator.Budget,
		CacheLifetime:        provider.CacheLifetime,
		OutputCeiling:        provider.MaxOutputTokens,
		Operator:             s.operator.Rules,
		Repositories:         s.operator.Repositories,
		SettingsInRepository: s.settingsInRepository,
		Logger:               s.logger,
	})
}

func reporting(stderr io.Writer) func(error) int {
	return func(err error) int {
		code, line := exitFor(err)
		if line != "" {
			fmt.Fprintln(stderr, line)
		}
		return code
	}
}

func reviewCommand(version string, args []string, stdout, stderr io.Writer, build Wire) int {
	o, err := parseReview(args, stderr)
	if err != nil {
		return exitForParsing(err)
	}
	report := reporting(stderr)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var previous *review.Artifact
	s, err := open(ctx, version, o, stderr, build, func(operator settings.Settings) error {
		if err := o.validate(operator); err != nil {
			return err
		}
		previous, err = readPrevious(o.previous)
		return err
	})
	if err != nil {
		return report(err)
	}
	if o.surface != "" {
		ctx = logging.Bind(ctx, logging.Surface(string(o.surface)))
	}
	source, err := newSource(ctx, sourceConfig{options: o, operator: s.operator, wiring: s.wiring, git: s.git, top: s.top, logger: s.logger, stdout: stdout, stderr: stderr})
	if err != nil {
		return report(err)
	}
	defer func() { _ = source.Close(context.WithoutCancel(ctx)) }()
	return report(s.reviewFrom(ctx, source, previous, o, stdout))
}

// Bounds the cost when other reviews keep being published first.
const maxStarts = 3

func (s *session) reviewFrom(ctx context.Context, source Source, previous *review.Artifact, o options, stdout io.Writer) error {
	for start := 1; ; start++ {
		err := s.reviewOnce(ctx, source, previous, o, stdout)
		if !errors.Is(err, herald.ErrSuperseded) || start == maxStarts {
			return err
		}
		s.logger.WithContext(ctx).Info("reviewing again, from the review published meanwhile", logging.Attempt(start+1))
	}
}

func (s *session) reviewOnce(ctx context.Context, source Source, previous *review.Artifact, o options, stdout io.Writer) error {
	request, publisher, err := source.Read(ctx)
	if err != nil {
		return err
	}
	if previous != nil {
		request.Previous = previous
	}

	transcript, transcriptPath, err := openTranscript(s.operator, request.Change.Standing.Head, time.Now())
	if err != nil {
		return err
	}
	var recorded persona.Transcript
	if transcript != nil {
		defer func() { _ = transcript.Close() }()
		recorded = transcript
	}
	artifact, err := s.convener(recorded).Review(ctx, request)
	if errors.Is(err, convener.ErrPrevious) {
		return misuse{err}
	}
	if err != nil {
		return err
	}
	ctx = logging.Bind(ctx, logging.Review(artifact.Change)...)
	return record(ctx, artifact, publisher, o, transcriptPath, stdout)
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

const outdatedNotice = "panel: the review is outdated and was not published: the change moved on its surface while it was reviewed"

// The one place a failure becomes what the person running the command sees:
// its exit status and its line on stderr.
func exitFor(err error) (int, string) {
	var failed *surfacev1.CouldNotPublish
	switch {
	case err == nil:
		return exitReviewed, ""
	// An outdated review is a correct review of a change that has since
	// moved: publishing nothing is the design, not a failure, and the change
	// is reviewed again as it now stands.
	case errors.Is(err, herald.ErrOutdated):
		return exitReviewed, outdatedNotice
	case errors.As(err, &misuse{}):
		return exitMisuse, "panel: " + err.Error()
	case errors.As(err, &failed) && failed.Published:
		return exitNotDone, "panel: the review is published, but an action it called for, or keeping its record, failed: " + err.Error()
	}
	return exitNotDone, "panel: " + err.Error()
}

// Asking for help is not a mistake.
func exitForParsing(parsing error) int {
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
