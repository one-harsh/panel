package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"github.com/one-harsh/panel/internal/review"
)

type Publisher interface {
	Publish(ctx context.Context, artifact review.Artifact) error
}

// What the person running the command can put right by running it
// differently, as opposed to a review that could not be done.
type misuse struct{ err error }

func (m misuse) Error() string { return m.err.Error() }
func (m misuse) Unwrap() error { return m.err }

// The artifact is written before anything is published, so a file that
// cannot be written leaves nothing behind that reads as a finished review.
// It quotes the change and what was found in it, so like the transcript it is
// created readable by its owner alone.
func record(ctx context.Context, artifact review.Artifact, publisher Publisher, o options, transcript string, out io.Writer) error {
	// The transcript was written whatever becomes of publishing, so it is
	// always named.
	if transcript != "" {
		defer fmt.Fprintf(out, "\nTranscript: %s\n", transcript)
	}
	if o.artifact != "" {
		encoded, err := artifact.Encoded()
		if err != nil {
			return err
		}
		if err := os.WriteFile(o.artifact, encoded, 0o600); err != nil {
			return fmt.Errorf("the artifact: %w", err)
		}
	}
	return publisher.Publish(ctx, artifact)
}

// What Panel cannot read is never taken as absent, so a previous review that
// cannot be read, or is not an artifact, fails the command before anything
// is spent on the model.
func readPrevious(file string) (*review.Artifact, error) {
	if file == "" {
		return nil, nil
	}
	content, err := os.ReadFile(file)
	if err != nil {
		return nil, misuse{fmt.Errorf("the previous review: %w", err)}
	}
	var previous review.Artifact
	if err := json.Unmarshal(content, &previous); err != nil {
		return nil, misuse{fmt.Errorf("the previous review, %s, is not an artifact: %w", file, err)}
	}
	return &previous, nil
}

func short(revision review.Revision) string {
	if len(revision) > 12 {
		return string(revision[:12])
	}
	return string(revision)
}

// The epoch in nanoseconds tells apart two reviews of one head that start in
// the same second.
func transcriptName(started time.Time, head review.Revision) string {
	return started.UTC().Format("20060102T150405Z") + "-" + short(head) + "-" + strconv.FormatInt(started.UnixNano(), 10) + ".jsonl"
}
