package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

type Review struct {
	ID   int64
	Head surfacev1.Revision
	Body string
	// Both false once it is dismissed.
	Approves        bool
	RequestsChanges bool
}

type ReviewEvent string

const (
	CommentReview        ReviewEvent = "COMMENT"
	RequestChangesReview ReviewEvent = "REQUEST_CHANGES"
	ApproveReview        ReviewEvent = "APPROVE"
)

type LineComment struct {
	Path  string
	Lines Lines
	Body  string
}

// Named by its first comment, as the discussion names a thread.
type Thread struct {
	ID      string
	Comment int64
	URL     string
	Body    string
	// The review that opened it.
	Review int64
	// Whether anyone edited Body since Panel posted it.
	Edited bool
	// Panel's own replies.
	Replies []string
	// Everyone else's, oldest first.
	Answers []Answer
}

type Answer struct {
	ID   string
	By   Account
	Body string
}

// Zero when GitHub names nobody, as for an account since deleted.
type Account struct {
	ID    int64
	Login string
}

func (c *Client) reviews(ctx context.Context, number int) ([]review, error) {
	var reviews []review
	err := c.pages(ctx, fmt.Sprintf("%s/pulls/%d/reviews", c.repository(), number), collect(&reviews))
	return reviews, err
}

// Told apart by the bot user's id, never by a login or by what a review says,
// since anyone can write a review that says it is Panel's.
func (c *Client) OwnReviews(ctx context.Context, number int) ([]Review, error) {
	reviews, err := c.reviews(ctx, number)
	if err != nil {
		return nil, err
	}
	var own []Review
	for _, r := range reviews {
		if r.User.ID == c.bot && r.SubmittedAt != nil {
			own = append(own, Review{ID: r.ID, Head: r.Commit, Body: r.Body, Approves: r.State == "APPROVED", RequestsChanges: r.State == "CHANGES_REQUESTED"})
		}
	}
	return own, nil
}

// One request creates the review and submits it, so it is visible whole or
// not at all, and it names its commit, so a push never receives it.
// TODO: a real App confirms GitHub refuses a commit that a force push took
// out of the pull request.
func (c *Client) Review(ctx context.Context, number int, head surfacev1.Revision, event ReviewEvent, body string, comments []LineComment) (int64, error) {
	type placed struct {
		Path      string `json:"path"`
		Body      string `json:"body"`
		Line      int    `json:"line"`
		Side      string `json:"side"`
		StartLine int    `json:"start_line,omitempty"`
		StartSide string `json:"start_side,omitempty"`
	}
	review := struct {
		Commit   surfacev1.Revision `json:"commit_id"`
		Event    ReviewEvent        `json:"event"`
		Body     string             `json:"body"`
		Comments []placed           `json:"comments,omitempty"`
	}{Commit: head, Event: event, Body: body}
	for _, comment := range comments {
		on := placed{Path: comment.Path, Body: comment.Body, Line: comment.Lines.End, Side: "RIGHT"}
		if comment.Lines.Start < comment.Lines.End {
			on.StartLine, on.StartSide = comment.Lines.Start, "RIGHT"
		}
		review.Comments = append(review.Comments, on)
	}
	sent, err := json.Marshal(review)
	if err != nil {
		return 0, err
	}
	var made struct {
		ID int64 `json:"id"`
	}
	err = c.call(ctx, http.MethodPost, fmt.Sprintf("%s/pulls/%d/reviews", c.repository(), number), sent, &made)
	return made.ID, err
}

func (c *Client) EditReview(ctx context.Context, number int, review int64, body string) error {
	sent, err := json.Marshal(map[string]string{"body": body})
	if err != nil {
		return err
	}
	return c.call(ctx, http.MethodPut, fmt.Sprintf("%s/pulls/%d/reviews/%d", c.repository(), number, review), sent, nil)
}

func (c *Client) Dismiss(ctx context.Context, number int, review int64, message string) error {
	sent, err := json.Marshal(map[string]string{"message": message})
	if err != nil {
		return err
	}
	return c.call(ctx, http.MethodPut, fmt.Sprintf("%s/pulls/%d/reviews/%d/dismissals", c.repository(), number, review), sent, nil)
}

// Panel's own threads from every review of the pull request, matched by the
// bot user's id because anyone can copy a finding's marker into a comment.
func (c *Client) OwnThreads(ctx context.Context, number int) ([]Thread, error) {
	var comments []reviewComment
	if err := c.pages(ctx, fmt.Sprintf("%s/pulls/%d/comments", c.repository(), number), collect(&comments)); err != nil {
		return nil, err
	}
	var threads []Thread
	replies, answers := map[int64][]string{}, map[int64][]Answer{}
	for _, said := range comments {
		switch {
		case said.User.ID != c.bot && said.InReplyTo != 0:
			answers[said.InReplyTo] = append(answers[said.InReplyTo], Answer{ID: said.NodeID, By: Account(said.User), Body: said.Body})
		case said.User.ID != c.bot:
		case said.InReplyTo != 0:
			replies[said.InReplyTo] = append(replies[said.InReplyTo], said.Body)
		default:
			threads = append(threads, Thread{ID: said.NodeID, Comment: said.ID, URL: said.URL, Body: said.Body, Review: said.Review})
		}
	}
	if len(threads) == 0 {
		return nil, nil
	}
	edited, err := c.editedThreads(ctx, number)
	if err != nil {
		return nil, err
	}
	for i := range threads {
		threads[i].Edited = edited[threads[i].ID]
		threads[i].Replies, threads[i].Answers = replies[threads[i].Comment], answers[threads[i].Comment]
	}
	return threads, nil
}
