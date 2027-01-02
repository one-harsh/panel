package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/one-harsh/panel/internal/rules/settings"
)

type options struct {
	head        string
	target      string
	staged      bool
	description string
	artifact    string
	previous    string
	report      string
	surface     settings.SurfaceName
	repository  string
	change      string
	request     string
	message     string
	wanted      string
	settings    string
	logLevel    string
	heads       []string
	given       map[string]bool
}

func parseReview(args []string, stderr io.Writer) (options, error) {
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
	flags.StringVar(&o.previous, "previous", "", "the artifact --artifact wrote for the change's previous review, whose findings this review carries")
	flags.StringVar(&o.report, "report", "", "a file to write the review to, as Markdown")
	flags.Func("surface", "the surface adapter, named in the operator's settings, to read the change from and publish to", func(name string) error {
		if name == "" {
			return errors.New("names a surface from the operator's settings")
		}
		o.surface = settings.SurfaceName(name)
		return nil
	})
	flags.StringVar(&o.repository, "repository", "", "with --surface, the repository as its host names it")
	flags.StringVar(&o.change, "change", "", "with --surface, the change as its host names it, such as a pull request number")
	flags.StringVar(&o.request, "request", "", "with --surface, the message that asked for this review as its host names it, such as a comment's number, to mark as seen")
	flags.StringVar(&o.settings, "settings", "", "the operator's settings file; "+settings.PathEnv+" otherwise")
	flags.StringVar(&o.logLevel, "log-level", "warn", "the least severe log line written to stderr")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	o.heads = flags.Args()
	o.head = "HEAD"
	if len(o.heads) > 0 {
		o.head = o.heads[0]
	}
	o.given = map[string]bool{}
	flags.Visit(func(f *flag.Flag) { o.given[f.Name] = true })
	return o, nil
}

func parseAnswer(args []string, stderr io.Writer) (options, error) {
	flags := flag.NewFlagSet("panel answer", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "usage: panel answer [flags]")
		flags.PrintDefaults()
		fmt.Fprintln(stderr, "\n"+answerExitStatus)
	}
	var o options
	flags.StringVar((*string)(&o.surface), "surface", "", "the surface adapter, named in the operator's settings, to read the question from and answer on")
	flags.StringVar(&o.repository, "repository", "", "the repository as its host names it")
	flags.StringVar(&o.change, "change", "", "the change as its host names it, such as a pull request number")
	flags.StringVar(&o.message, "message", "", "the question as its host names it, such as a comment's number")
	flags.StringVar(&o.wanted, "review-wanted", "", "a file to create when the question, or a new problem found while answering it, calls for a review, which whatever runs this must then start; the answer says that one is starting")
	flags.StringVar(&o.settings, "settings", "", "the operator's settings file; "+settings.PathEnv+" otherwise")
	flags.StringVar(&o.logLevel, "log-level", "warn", "the least severe log line written to stderr")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	o.heads = flags.Args()
	return o, nil
}

func (o options) validateAnswer(operator settings.Settings) error {
	switch {
	case len(o.heads) > 0:
		return fmt.Errorf("panel answer takes flags alone, not %q", o.heads[0])
	case o.surface == "" || o.repository == "" || o.change == "" || o.message == "":
		return errors.New("panel answer needs --surface, --repository, --change and --message")
	}
	return o.validateSurface(operator)
}

// Everything the command was asked for is checked here, once the operator's
// settings are known. A change read from a surface is the host's, so what
// names one from local revisions does not go with it; and the host's names go
// only with a surface.
// TODO: a CI entry point names the repository and the change itself; until
// one does, they are given by hand.
func (o options) validate(operator settings.Settings) error {
	switch {
	// Flags stop at the first argument that is not one, so a flag written
	// after the head reads as a second head; saying so names the mistake.
	case len(o.heads) > 1 && strings.HasPrefix(o.heads[1], "-"):
		return fmt.Errorf("flags go before the head, so %q was read as a second head", o.heads[1])
	case len(o.heads) > 1:
		return errors.New("review one head at a time")
	}
	if o.surface == "" {
		for _, name := range []string{"repository", "change", "request"} {
			if o.given[name] {
				return fmt.Errorf("--%s goes with a change on a surface; name the surface with --surface", name)
			}
		}
		return nil
	}
	for _, name := range []string{"target", "staged", "description"} {
		if o.given[name] {
			return fmt.Errorf("--%s names a change from local revisions; with --surface, the surface names the change", name)
		}
	}
	if o.given["report"] {
		return errors.New("--report writes the review the terminal shows; with --surface, the review is published to the surface")
	}
	if o.given["previous"] {
		return errors.New("--previous hands in the previous review of a local change; with --surface, the surface keeps the change's reviews")
	}
	switch {
	case len(o.heads) > 0:
		return errors.New("a head names a change from local revisions; with --surface, the surface names the change")
	case o.repository == "" || o.change == "":
		return errors.New("--surface needs --repository and --change: the repository and the change as the surface's host names them")
	}
	return o.validateSurface(operator)
}

func (o options) validateSurface(operator settings.Settings) error {
	surface, named := operator.Surfaces[o.surface]
	if !named {
		return fmt.Errorf("the operator's settings name no surface %q", o.surface)
	}
	for _, name := range surface.Environment {
		if _, set := os.LookupEnv(name); !set {
			return fmt.Errorf("surfaces.%s.environment lists %s, which is not set", o.surface, name)
		}
	}
	return nil
}
