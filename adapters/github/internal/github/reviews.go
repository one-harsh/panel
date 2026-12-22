package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func (c *Client) reviews(ctx context.Context, number int) ([]review, error) {
	var reviews []review
	err := c.pages(ctx, fmt.Sprintf("%s/pulls/%d/reviews", c.repository(), number), collect(&reviews))
	return reviews, err
}

// Told apart by the bot user's id, never by a login or by what a review says,
// since anyone can write a review that says it is Panel's.
// TODO: a real App confirms a review submitted a second earlier is listed.
func (c *Client) OwnReviews(ctx context.Context, number int) ([]string, error) {
	reviews, err := c.reviews(ctx, number)
	if err != nil {
		return nil, err
	}
	var bodies []string
	for _, r := range reviews {
		if r.User.ID == c.bot && r.SubmittedAt != nil {
			bodies = append(bodies, r.Body)
		}
	}
	return bodies, nil
}

// One request creates the review and submits it, so it is visible whole or
// not at all, and it names its commit, so a push never receives it.
// TODO: a real App confirms GitHub refuses a commit that a force push took
// out of the pull request.
func (c *Client) Review(ctx context.Context, number int, head surfacev1.Revision, body string) error {
	sent, err := json.Marshal(map[string]string{"commit_id": string(head), "event": "COMMENT", "body": body})
	if err != nil {
		return err
	}
	return c.call(ctx, http.MethodPost, fmt.Sprintf("%s/pulls/%d/reviews", c.repository(), number), sent, nil)
}
