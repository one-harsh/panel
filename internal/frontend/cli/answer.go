package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"os/signal"
)

const answerExitStatus = "Exit status: 1, since answering questions is not available yet; 2 when the command was misused."

func answerCommand(version string, args []string, stderr io.Writer, build Wire) int {
	o, err := parseAnswer(args, stderr)
	if err != nil {
		return exitForParsing(err)
	}
	report := reporting(stderr)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if _, err := open(ctx, version, o, stderr, build, o.validateAnswer); err != nil {
		return report(err)
	}
	// TODO: read the question from the surface, and answer it there.
	return report(errors.New("answering questions is not available yet"))
}
