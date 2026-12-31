package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// A comment in the pull request's conversation, on no line of its diff.
type Message struct {
	Number int64
	ID     string
	By     Account
	Body   string
	At     time.Time
	// Written by Panel itself.
	Own    bool
	Edited bool
}

func (c *Client) ConversationMessages(ctx context.Context, number int) ([]Message, error) {
	var comments []comment
	if err := c.pages(ctx, fmt.Sprintf("%s/issues/%d/comments", c.repository(), number), collect(&comments)); err != nil {
		return nil, err
	}
	messages := make([]Message, len(comments))
	for i, said := range comments {
		messages[i] = Message{Number: said.ID, ID: said.NodeID, By: Account(said.User), Body: said.Body, At: said.CreatedAt, Own: said.User.ID == c.bot, Edited: said.UpdatedAt.After(said.CreatedAt)}
	}
	return messages, nil
}

func (c *Client) Comment(ctx context.Context, number int, body string) error {
	sent, err := json.Marshal(map[string]string{"body": body})
	if err != nil {
		return err
	}
	return c.call(ctx, http.MethodPost, fmt.Sprintf("%s/issues/%d/comments", c.repository(), number), sent, nil)
}
