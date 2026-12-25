package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"

	"github.com/muesli/termenv"

	"github.com/one-harsh/panel/internal/convener"
	"github.com/one-harsh/panel/internal/herald"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/surface/adapter"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
	"github.com/one-harsh/panel/protocol/surface/v1/client"
)

type Launcher interface {
	Launch(ctx context.Context, args []string, logger *logging.Logger) (*client.Client, error)
}

// Panel's own terminal adapter is built beside it, so it is found beside the
// executable Panel was started from, through any link to that executable.
type besidePanel struct {
	executable func() (string, error)
	stderr     io.Writer
}

func (b besidePanel) Launch(ctx context.Context, args []string, logger *logging.Logger) (*client.Client, error) {
	program, err := locate(b.executable, runtime.GOOS)
	if err != nil {
		return nil, fmt.Errorf("finding panel-terminal beside panel: %w", err)
	}
	return TerminalAt(program, b.stderr).Launch(ctx, args, logger)
}

func locate(executable func() (string, error), goos string) (string, error) {
	self, err := executable()
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(self)
	if err != nil {
		return "", err
	}
	name := "panel-terminal"
	if goos == "windows" {
		name += ".exe"
	}
	return filepath.Join(filepath.Dir(resolved), name), nil
}

// A scenario names the panel-terminal it built; Panel names the one beside
// it.
func TerminalAt(program string, stderr io.Writer) Launcher {
	return terminalAt{program: program, stderr: stderr}
}

type terminalAt struct {
	program string
	stderr  io.Writer
}

func (t terminalAt) Launch(ctx context.Context, args []string, logger *logging.Logger) (*client.Client, error) {
	// Said with the way around it, rather than as the failure to run it.
	if _, err := os.Stat(t.program); errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("there is no panel-terminal at %s to show the review: build it beside panel, or publish to a surface adapter with --surface", t.program)
	} else if err != nil {
		return nil, fmt.Errorf("panel-terminal at %s: %w", t.program, err)
	}
	return adapter.StartTerminal(ctx, append([]string{t.program}, args...), t.stderr, logger)
}

const wrapAt = 100

type display struct {
	terminal bool
	width    int
	dark     bool
}

// TODO: a terminal's report wraps at a fixed width, as it did when Panel laid
// it out itself; whether it follows the terminal's own width is the user's
// call.
func displayFor(out io.Writer) display {
	if !isTerminal(out) {
		return display{}
	}
	// Only the program holding the terminal can ask it its background, and
	// panel-terminal's output is a file, so Panel asks.
	return display{terminal: true, width: wrapAt, dark: termenv.NewOutput(out.(*os.File)).HasDarkBackground()}
}

type handover struct {
	change      review.Change
	description string
	out         string
	report      string
	display     display
}

func (h handover) args() []string {
	args := []string{
		"--repository", h.change.Repository,
		"--head", string(h.change.Standing.Head),
		"--merge-base", string(h.change.Standing.MergeBase),
		"--target", h.change.Standing.Target,
		"--description", h.description,
		"--out", h.out,
	}
	if h.report != "" {
		args = append(args, "--report", h.report)
	}
	if h.display.terminal {
		background := "light"
		if h.display.dark {
			background = "dark"
		}
		args = append(args, "--terminal", "--width", strconv.Itoa(h.display.width), "--background", background)
	}
	return args
}

type terminalSource struct {
	checkout *checkout
	launcher Launcher
	reader   repository.Reader
	options  options
	display  display
	trailer  string
	retry    herald.Retry
	logger   *logging.Logger
	out      io.Writer
	private  string
	session  *adapterSource
}

func (s *terminalSource) Read(ctx context.Context) (convener.Request, Publisher, error) {
	obtained, named, err := s.checkout.Read(ctx)
	if err != nil {
		return convener.Request{}, nil, err
	}
	handed, err := s.handOver(obtained.Change)
	if err != nil {
		return convener.Request{}, nil, err
	}
	calling, err := s.launcher.Launch(ctx, handed.args(), s.logger)
	if err != nil {
		return convener.Request{}, nil, err
	}
	s.session = &adapterSource{
		client:     calling,
		reader:     s.reader,
		repository: obtained.Change.Repository,
		change:     string(obtained.Change.Standing.Head),
		base:       obtained.BaseRevision,
		trailer:    s.trailer,
		retry:      s.retry,
		logger:     s.logger,
	}
	request, relay, err := s.session.Read(ctx)
	if err != nil {
		return convener.Request{}, nil, refusedIsMisuse(err)
	}
	return request, &terminalPublisher{relay: relay, reader: s.reader, ref: s.options.head, reviewed: named, laidOut: handed.out, out: s.out}, nil
}

// Panel hands the built-in the change it then asks for, so a refusal is the
// command asking for what cannot be shown.
func refusedIsMisuse(err error) error {
	var refused *surfacev1.NotThisAdapters
	if errors.As(err, &refused) {
		return misuse{err}
	}
	return err
}

// The description quotes the change, so like the artifact it is readable by
// its owner alone, in a directory only its owner can enter.
func (s *terminalSource) handOver(change review.Change) (handover, error) {
	private, err := os.MkdirTemp("", "panel-")
	if err != nil {
		return handover{}, err
	}
	s.private = private
	handed := handover{
		change:      change,
		description: filepath.Join(private, "description"),
		out:         filepath.Join(private, "report"),
		report:      s.options.report,
		display:     s.display,
	}
	if err := os.WriteFile(handed.description, []byte(change.Description), 0o600); err != nil {
		return handover{}, fmt.Errorf("the description handed to panel-terminal: %w", err)
	}
	return handed, nil
}

// The adapter is ended before its files are removed, so none is still open
// when they go; they go whether or not a review was published.
func (s *terminalSource) Close(ctx context.Context) error {
	var err error
	if s.session != nil {
		err = s.session.Close(ctx)
	}
	if s.private != "" {
		if removed := os.RemoveAll(s.private); removed != nil {
			s.logger.WithContext(ctx).Warn("the files handed to panel-terminal were not removed", logging.Error(removed))
			err = errors.Join(err, removed)
		}
	}
	return err
}

type terminalPublisher struct {
	relay    Publisher
	reader   repository.Reader
	ref      string
	reviewed review.Revision
	laidOut  string
	out      io.Writer
}

// Panel copies what panel-terminal laid out, byte for byte, and lays out
// nothing itself.
func (p *terminalPublisher) Publish(ctx context.Context, artifact review.Artifact) error {
	if err := p.relay.Publish(ctx, artifact); err != nil {
		return err
	}
	if err := p.copyOut(); err != nil {
		return fmt.Errorf("the report panel-terminal laid out: %w", err)
	}
	// A review of a commit since left behind is still a correct review of
	// that commit; it says which one, rather than being thrown away. On a
	// surface, the Herald asks the host instead.
	if now, err := p.reader.Resolve(ctx, p.ref); err == nil && now != p.reviewed {
		fmt.Fprintf(p.out, "\n%s has moved to %s since; this review is of %s.\n", p.ref, short(now), short(p.reviewed))
	}
	return nil
}

func (p *terminalPublisher) copyOut() error {
	file, err := os.Open(p.laidOut)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	_, err = io.Copy(p.out, file)
	return err
}
