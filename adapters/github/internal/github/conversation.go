package github

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// A comment on the pull request, in its conversation or on its code.
type Message struct {
	Number int64
	ID     string
	By     Account
	Body   string
	At     time.Time
	// Written by Panel itself.
	Own    bool
	Edited bool
	// Nil in the conversation.
	On *CodeThread
}

type CodeThread struct {
	// The comment that opened it, and its id, empty once it is deleted.
	Root   int64
	ID     string
	Anchor *surfacev1.Anchor
}

// The conversation's first, then those on the code.
func (c *Client) Messages(ctx context.Context, number int) ([]Message, error) {
	var conversation []comment
	if err := c.pages(ctx, fmt.Sprintf("%s/issues/%d/comments", c.repository(), number), collect(&conversation)); err != nil {
		return nil, err
	}
	var onCode []reviewComment
	if err := c.pages(ctx, fmt.Sprintf("%s/pulls/%d/comments", c.repository(), number), collect(&onCode)); err != nil {
		return nil, err
	}
	messages := make([]Message, 0, len(conversation)+len(onCode))
	for _, said := range conversation {
		messages = append(messages, c.message(said))
	}
	ids := map[int64]string{}
	for _, said := range onCode {
		ids[said.ID] = said.NodeID
	}
	for _, said := range onCode {
		message := c.message(said.comment)
		root := cmp.Or(said.InReplyTo, said.ID)
		message.On = &CodeThread{Root: root, ID: ids[root], Anchor: said.anchor()}
		messages = append(messages, message)
	}
	return messages, nil
}

func (c *Client) message(said comment) Message {
	return Message{Number: said.ID, ID: said.NodeID, By: Account(said.User), Body: said.Body, At: said.CreatedAt, Own: said.User.ID == c.bot, Edited: said.UpdatedAt.After(said.CreatedAt)}
}

func (m Message) Comment() surfacev1.Comment {
	said := surfacev1.Comment{ID: m.ID, Author: m.By.Login, Body: m.Body, At: m.At}
	if m.On != nil {
		said.Anchor = m.On.Anchor
		if m.On.ID != "" {
			said.Thread = &m.On.ID
		}
	}
	return said
}

func (c *Client) Comment(ctx context.Context, number int, body string) error {
	sent, err := json.Marshal(map[string]string{"body": body})
	if err != nil {
		return err
	}
	return c.call(ctx, http.MethodPost, fmt.Sprintf("%s/issues/%d/comments", c.repository(), number), sent, nil)
}
