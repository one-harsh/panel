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
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/review"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const answerExitStatus = "Exit status: 0 when the question was answered, or was not one to answer: already answered, or asked by someone who " +
	"cannot write to the repository; 1 when it could not be answered, or the review it started failed; 2 when the command was misused."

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
	if err := source.begin(ctx); err != nil {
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
	relay := source.relay
	if source.request != "" {
		relay.Acknowledge(ctx, source.request)
	}
	read, err := source.client.ReadChange(ctx)
	if err != nil {
		return err
	}
	answer, err := s.ask(ctx, source, read, asked.Message, stdout)
	if err == nil {
		// The review reads the answer back from the surface, so it starts only once the answer is posted.
		if err := relay.Answer(ctx, message, read.Change, answer); err != nil || !answer.ReviewFollows() {
			return err
		}
		return s.reviewFrom(ctx, source, nil, o, stdout)
	}
	// Only a reason meant for people is posted; the log holds any other.
	reason := "something went wrong while looking into it"
	var notAnswered *convener.NotAnswered
	if errors.As(err, &notAnswered) {
		reason = notAnswered.Reason
	}
	return errors.Join(err, relay.CouldNotAnswer(ctx, message, read.Change, reason))
}

func (s *session) ask(ctx context.Context, source *adapterSource, read surfacev1.ReadChangeResult, message surfacev1.Comment, stdout io.Writer) (review.MessageAnswer, error) {
	change, base, err := source.held(ctx, read)
	if err != nil {
		return review.MessageAnswer{}, err
	}
	previous, none, err := source.lastReview(ctx, change)
	if err != nil {
		return review.MessageAnswer{}, err
	}
	on, said, err := s.askedOn(ctx, source, read, message, previous)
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
		Change: change, BaseRevision: base, Previous: previous, Asked: saidIn(message), Before: s.answeredBefore(ctx, read, said), On: on,
	})
	answer.Unreviewed = none
	return answer, err
}

// The thread the message is on, one of Panel's own or people's on the code, and
// the ids of what was said there before it. Nil in the main conversation.
func (s *session) askedOn(ctx context.Context, source *adapterSource, read surfacev1.ReadChangeResult, message surfacev1.Comment, previous *review.Artifact) (*convener.AskedOn, []string, error) {
	answers := answersIn(read)
	var said []string
	if keeps := source.declared.PreviousReview; previous != nil && keeps != nil && *keeps {
		held, err := source.client.ReadPrevious(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("reading Panel's threads back from the surface: %w", err)
		}
		// By the reply, since one on a thread about no code may name no thread.
		for _, each := range held.Threads {
			at := slices.IndexFunc(each.Replies, func(reply surfacev1.Reply) bool { return reply.ID == message.ID })
			if at < 0 {
				continue
			}
			each.Replies = each.Replies[:at]
			for _, reply := range each.Replies {
				said = append(said, reply.ID)
			}
			return &convener.AskedOn{Thread: threadFrom(each, answers)}, said, nil
		}
	}
	if message.Thread == nil || message.Anchor == nil {
		return nil, nil, nil
	}
	on := convener.AskedOn{Anchor: anchorFrom(*message.Anchor)}
	for _, comment := range read.Discussion {
		if comment.ID == message.ID {
			break
		}
		if comment.Thread != nil && *comment.Thread == *message.Thread {
			on.Replies = append(on.Replies, convener.Reply{By: comment.Author, Role: convener.ReplyRole(comment.Role), Body: comment.Body, Answer: answers[comment.ID]})
			said = append(said, comment.ID)
		}
	}
	return &on, said, nil
}

func anchorFrom(anchor surfacev1.Anchor) review.Anchor {
	at := review.Anchor{Kind: review.AnchorKind(anchor.Kind)}
	if anchor.Path != nil {
		at.Path = *anchor.Path
	}
	if anchor.StartLine != nil && anchor.EndLine != nil {
		at.StartLine, at.EndLine = *anchor.StartLine, *anchor.EndLine
	}
	return at
}

// What Panel answered elsewhere on the change, leaving out the thread's own. A
// question deleted since leaves its answer with nothing to answer, so both are
// left out.
func (s *session) answeredBefore(ctx context.Context, read surfacev1.ReadChangeResult, thread []string) []review.Reply {
	var before []review.Reply
	left := 0
	for _, given := range read.Answers {
		if slices.Contains(thread, given.To) {
			continue
		}
		at := slices.IndexFunc(read.Discussion, func(comment surfacev1.Comment) bool { return comment.ID == given.To })
		if at < 0 {
			left++
			continue
		}
		asked := saidIn(read.Discussion[at])
		asked.Answer = given.Text
		before = append(before, asked)
	}
	if left > 0 {
		s.logger.WithContext(ctx).Warn("earlier answers not shown to the Scout: the surface gives no comment they answer", logging.Problems(left))
	}
	return before
}

func saidIn(comment surfacev1.Comment) review.Reply {
	return review.Reply{By: comment.Author, ByAuthor: comment.Role == surfacev1.RoleAuthor, Body: comment.Body}
}
