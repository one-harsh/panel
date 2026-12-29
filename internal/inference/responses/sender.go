package responses

import (
	"context"
	"errors"
	"fmt"

	openai "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	sdk "github.com/openai/openai-go/v4/responses"

	"github.com/one-harsh/panel/internal/inference"
)

var _ Sender = (*client)(nil)

type Config struct {
	BaseURL string
	APIKey  string
}

type client struct {
	responses sdk.ResponseService
}

func NewSender(config Config) Sender {
	// The provider retries only what these retries leave out, so the SDK's
	// retries are pinned rather than left to its defaults.
	settings := []option.RequestOption{option.WithAPIKey(config.APIKey), option.WithMaxRetries(2), option.WithHTTPClient(inference.NewHTTPClient())}
	if config.BaseURL != "" {
		settings = append(settings, option.WithBaseURL(config.BaseURL))
	}
	return &client{responses: openai.NewClient(settings...).Responses}
}

func (c *client) Send(ctx context.Context, params sdk.ResponseNewParams) (*sdk.Response, error) {
	// A long answer outlives the time a single response is allowed to take,
	// so it is streamed, and its last event carries the whole response.
	stream := c.responses.NewStreaming(ctx, params)
	defer func() { _ = stream.Close() }()
	for stream.Next() {
		event := stream.Current()
		switch event.Type {
		case "response.completed", "response.incomplete":
			return &event.Response, nil
		case "response.failed":
			// What a response spent before it failed is returned with its failure.
			failed := event.Response.Error
			return &event.Response, fmt.Errorf("the response failed: %s: %s", failed.Code, failed.Message)
		case "error":
			return nil, fmt.Errorf("the response failed: %s: %s", event.Code, event.Message)
		}
	}
	if err := stream.Err(); err != nil {
		return nil, err
	}
	return nil, errors.New("the response ended before its last event")
}
