package messages

import (
	"context"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/one-harsh/panel/internal/inference"
)

var _ Sender = (*client)(nil)

type Config struct {
	BaseURL string
	APIKey  string
}

type client struct {
	messages sdk.MessageService
}

func NewSender(config Config) Sender {
	// The provider retries only what these retries leave out, so the SDK's
	// retries are pinned rather than left to its defaults.
	settings := []option.RequestOption{option.WithAPIKey(config.APIKey), option.WithMaxRetries(2), option.WithHTTPClient(inference.NewHTTPClient())}
	if config.BaseURL != "" {
		settings = append(settings, option.WithBaseURL(config.BaseURL))
	}
	return &client{messages: sdk.NewClient(settings...).Messages}
}

func (c *client) Send(ctx context.Context, params sdk.MessageNewParams) (*sdk.Message, error) {
	// A request that only populates the store for a shared opening generates
	// nothing, and the API refuses to stream nothing.
	if params.MaxTokens == 0 {
		return c.messages.New(ctx, params)
	}

	// A long answer outlives the time a single response is allowed to take,
	// so every other request is streamed and gathered here.
	stream := c.messages.NewStreaming(ctx, params)
	message := sdk.Message{}
	for stream.Next() {
		if err := message.Accumulate(stream.Current()); err != nil {
			return nil, err
		}
	}
	// What a stream spent before it failed is returned with its failure.
	if err := stream.Err(); err != nil {
		return &message, err
	}
	return &message, nil
}
