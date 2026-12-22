package adapter

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func (a *Adapter) Publish(ctx context.Context, params surfacev1.PublishParams) (surfacev1.PublishResult, error) {
	if params.Change.Repository != a.repository {
		return surfacev1.PublishResult{}, &surfacev1.CouldNotPublish{
			Message: fmt.Sprintf("the review is of %s, and this session is for %s", params.Change.Repository, a.repository)}
	}
	marker := markerOf(params.Key)
	body, err := bodyOf(params.Review, marker)
	if err != nil {
		return surfacev1.PublishResult{}, err
	}
	reviews, err := a.host.OwnReviews(ctx, a.number)
	if err != nil {
		return surfacev1.PublishResult{}, notPublished(err)
	}
	// An attempt whose answer was lost may still have published the review.
	if slices.ContainsFunc(reviews, func(review string) bool { return strings.Contains(review, marker) }) {
		fmt.Fprintln(a.log, "panel-github: an earlier attempt published this review, so it is not published again")
	} else if err := a.host.Review(ctx, a.number, params.Change.Head, body); err != nil {
		return surfacev1.PublishResult{}, notPublished(err)
	}
	return surfacev1.PublishResult{Threads: []surfacev1.Placement{}}, nil
}

// The key is any text, so it is hashed: nothing in it can end the comment
// that hides it.
func markerOf(key string) string {
	return fmt.Sprintf("<!-- panel:review:%x -->", sha256.Sum256([]byte(key)))
}

// TODO: a real App confirms GitHub counts characters, not bytes.
const maxBody = 65_536

// Nothing is silently lost: a review too long for GitHub is refused, never
// cut short.
// TODO: what does not fit moves to Panel's check run.
func bodyOf(review surfacev1.Publication, marker string) (string, error) {
	body := layout.Markdown(review, layout.GitHub, true) + "\n" + marker
	if length := utf8.RuneCountInString(body); length > maxBody {
		return "", &surfacev1.CouldNotPublish{
			Message: fmt.Sprintf("the review is %d characters long, and GitHub takes at most %d in one post", length, maxBody)}
	}
	return body, nil
}

// Publishing is one request, so whatever failed, no review is known to be
// visible. When only the answer was lost, trying again finds the review by
// its key.
func notPublished(err error) error {
	var refused *surfacev1.NotPermitted
	if errors.As(err, &refused) {
		return refused
	}
	message := err.Error()
	var failed surfacev1.WireError
	if errors.As(err, &failed) {
		message = failed.WireMessage()
	}
	return &surfacev1.CouldNotPublish{Message: message, Retryable: surfacev1.Retryable(err)}
}
