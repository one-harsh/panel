package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"time"

	"github.com/one-harsh/panel/internal/convener"
	"github.com/one-harsh/panel/internal/herald"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/review"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const answerExitStatus = "Exit status: 0 when the question was answered, or was not one to answer: already answered, or asked by someone who " +
	"cannot write to the repository; 1 when it could not be answered; 2 when the command was misused."

func answerCommand(version string, args []string, stdout, stderr io.Writer, build Wire) int {
	o, err := parseAnswer(args, stderr)
	if err != nil {
		return exitForParsing(err)
	}
	report := reporting(stderr)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	s, err := open(ctx, version, o, stderr, build, o.validateAnswer)
	if err != nil {
		return report(err)
	}
	ctx = logging.Bind(ctx, logging.Surface(string(o.surface)))
	source, err := newAdapterSource(ctx, sourceConfig{options: o, operator: s.operator, wiring: s.wiring, git: s.git, logger: s.logger}, o.message)
	if err != nil {
		return report(err)
	}
	defer func() { _ = source.Close(context.WithoutCancel(ctx)) }()
	return report(s.answer(ctx, source, o, stdout, stderr))
}

func (s *session) answer(ctx context.Context, source *adapterSource, o options, stdout, stderr io.Writer) error {
	message := o.message
	initialized, err := source.initialize(ctx)
	if err != nil {
		return err
	}
	asked, err := source.client.ReadMessage(ctx, surfacev1.ReadMessageParams{Message: message})
	if err != nil {
		return err
	}
	switch {
	case !asked.CanWrite:
		fmt.Fprintln(stderr, "panel: not answered: whoever asked cannot write to the repository")
		return nil
	case asked.Answered:
		fmt.Fprintln(stderr, "panel: not answered again: Panel has already answered this")
		return nil
	}
	relay := herald.NewRelay(source.client, initialized.Capabilities, "", source.retry, s.logger)
	if source.request != "" {
		relay.Acknowledge(ctx, source.request)
	}
	read, err := source.client.ReadChange(ctx)
	if err != nil {
		return err
	}
	answer, err := s.ask(ctx, source, initialized.Capabilities, read, asked.Message, stdout)
	if err == nil {
		// A first review has no earlier one to weigh a reported problem after.
		checks := len(answer.Reported) > 0 && !answer.Unreviewed
		answer.ReviewFollows = (answer.MayChangeVerdict || checks) && o.wanted != ""
		if err := relay.Answer(ctx, message, read.Change, answer); err != nil || !answer.ReviewFollows {
			return err
		}
		// Only once the answer is posted, since the review reads it.
		if err := os.WriteFile(o.wanted, nil, 0o600); err != nil {
			return fmt.Errorf("the review the question calls for: %w", err)
		}
		return nil
	}
	// Only a reason meant for people is posted; the log holds any other.
	reason := "something went wrong while looking into it"
	var notAnswered *convener.NotAnswered
	if errors.As(err, &notAnswered) {
		reason = notAnswered.Reason
	}
	return errors.Join(err, relay.CouldNotAnswer(ctx, message, read.Change, reason))
}

func (s *session) ask(ctx context.Context, source *adapterSource, declared surfacev1.Capabilities, read surfacev1.ReadChangeResult, message surfacev1.Comment, stdout io.Writer) (review.MessageAnswer, error) {
	change, base, err := source.held(ctx, read)
	if err != nil {
		return review.MessageAnswer{}, err
	}
	previous, none, err := source.lastReview(ctx, declared, change)
	if err != nil {
		return review.MessageAnswer{}, err
	}
	transcript, path, err := openTranscript(s.operator, change.Standing.Head, time.Now())
	if err != nil {
		return review.MessageAnswer{}, err
	}
	var recorded persona.Transcript
	if transcript != nil {
		defer func() { _ = transcript.Close() }()
		defer fmt.Fprintf(stdout, "Transcript: %s\n", path)
		recorded = transcript
	}
	answer, err := s.convener(recorded).Answer(ctx, convener.Question{
		Change: change, BaseRevision: base, Previous: previous, Asked: saidIn(message), Before: s.answeredBefore(ctx, read),
	})
	answer.Unreviewed = none
	return answer, err
}

// A question deleted since leaves its answer with nothing to answer, so both
// are left out.
func (s *session) answeredBefore(ctx context.Context, read surfacev1.ReadChangeResult) []review.Reply {
	var before []review.Reply
	for _, given := range read.Answers {
		at := slices.IndexFunc(read.Discussion, func(comment surfacev1.Comment) bool { return comment.ID == given.To })
		if at >= 0 {
			asked := saidIn(read.Discussion[at])
			asked.Answer = given.Text
			before = append(before, asked)
		}
	}
	if left := len(read.Answers) - len(before); left > 0 {
		s.logger.WithContext(ctx).Warn("earlier answers not shown to the Scout: the surface gives no comment they answer", logging.Problems(left))
	}
	return before
}

func saidIn(comment surfacev1.Comment) review.Reply {
	return review.Reply{By: comment.Author, ByAuthor: comment.Role == surfacev1.RoleAuthor, Body: comment.Body}
}
