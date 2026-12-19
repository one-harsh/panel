package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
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
func record(ctx context.Context, artifact review.Artifact, publishers []Publisher, o options, transcript string, out io.Writer) error {
	// The transcript was written whatever becomes of publishing, so it is
	// always named.
	if transcript != "" {
		defer fmt.Fprintf(out, "\nTranscript: %s\n", transcript)
	}
	if o.artifact != "" {
		encoded, err := json.MarshalIndent(artifact, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(o.artifact, append(encoded, '\n'), 0o600); err != nil {
			return fmt.Errorf("the artifact: %w", err)
		}
	}
	for _, publisher := range publishers {
		if err := publisher.Publish(ctx, artifact); err != nil {
			return err
		}
	}
	return nil
}

func short(revision review.Revision) string {
	if len(revision) > 12 {
		return string(revision[:12])
	}
	return string(revision)
}

func transcriptName(started time.Time, head review.Revision) string {
	return started.UTC().Format("20060102T150405Z") + "-" + short(head) + ".jsonl"
}

// Written only once there is a review to write, so a review that could not be
// done leaves no report behind; like the artifact, it is created readable by
// its owner alone.
type reportFile struct{ path string }

func (r reportFile) Write(document []byte) (int, error) {
	if err := os.WriteFile(r.path, document, 0o600); err != nil {
		return 0, fmt.Errorf("the report: %w", err)
	}
	return len(document), nil
}
