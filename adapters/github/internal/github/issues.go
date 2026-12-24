package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/one-harsh/panel/adapters/internal/transport"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// REST names no pull request's closing issues, so this one read is GraphQL.
const closingIssuesQuery = `query($owner: String!, $name: String!, $number: Int!, $after: String) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $number) {
      closingIssuesReferences(first: 100, after: $after) {
        nodes { number title body repository { nameWithOwner } }
        pageInfo { hasNextPage endCursor }
      }
    }
  }
}`

func (c *Client) ClosingIssues(ctx context.Context, number int) ([]surfacev1.Issue, error) {
	var (
		issues []surfacev1.Issue
		after  *string
	)
	for page := 0; ; page++ {
		if page == transport.MaxPages {
			return nil, &surfacev1.CouldNotRead{Message: fmt.Sprintf("closing issues: more than %d pages", transport.MaxPages)}
		}
		var data struct {
			Repository *struct {
				PullRequest *struct {
					Closing struct {
						Nodes []struct {
							Number     int    `json:"number"`
							Title      string `json:"title"`
							Body       string `json:"body"`
							Repository struct {
								NameWithOwner string `json:"nameWithOwner"`
							} `json:"repository"`
						} `json:"nodes"`
						PageInfo struct {
							HasNextPage bool   `json:"hasNextPage"`
							EndCursor   string `json:"endCursor"`
						} `json:"pageInfo"`
					} `json:"closingIssuesReferences"`
				} `json:"pullRequest"`
			} `json:"repository"`
		}
		variables := map[string]any{"owner": c.owner, "name": c.name, "number": number, "after": after}
		if err := c.query(ctx, closingIssuesQuery, variables, &data); err != nil {
			return nil, err
		}
		if data.Repository == nil || data.Repository.PullRequest == nil {
			return nil, &surfacev1.NotThisAdapters{Message: fmt.Sprintf("closing issues: GitHub holds no pull request %d on %s/%s", number, c.owner, c.name)}
		}
		closing := data.Repository.PullRequest.Closing
		for _, node := range closing.Nodes {
			issues = append(issues, surfacev1.Issue{
				Reference: c.reference(node.Number, node.Repository.NameWithOwner),
				Title:     node.Title,
				Body:      node.Body,
			})
		}
		if !closing.PageInfo.HasNextPage {
			return issues, nil
		}
		cursor := closing.PageInfo.EndCursor
		after = &cursor
	}
}

func (c *Client) reference(number int, repository string) string {
	if strings.EqualFold(repository, c.owner+"/"+c.name) {
		repository = ""
	}
	return repository + "#" + strconv.Itoa(number)
}

func (c *Client) graphqlURL() *url.URL {
	graphql := *c.api
	// TODO: the live lane confirms GitHub Enterprise Server serves GraphQL at
	// /api/graphql beside its REST API at /api/v3.
	if strings.HasSuffix(graphql.Path, "/api/v3") {
		graphql.Path = strings.TrimSuffix(graphql.Path, "/v3") + "/graphql"
	} else {
		graphql.Path += "/graphql"
	}
	return &graphql
}

func (c *Client) query(ctx context.Context, query string, variables map[string]any, into any) error {
	body, err := json.Marshal(map[string]any{"query": query, "variables": variables})
	if err != nil {
		return err
	}
	asked := request{method: http.MethodPost, target: c.graphqlURL()}
	header, got, err := c.send(ctx, asked, body)
	if err != nil {
		return err
	}
	var answer struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := decode(asked, got, &answer); err != nil {
		return err
	}
	if len(answer.Errors) > 0 {
		// GraphQL answers a spent rate limit with a 200 and an error.
		// TODO: the live lane confirms what GitHub answers for a closing issue
		// in a repository the token cannot read; an error fails the read.
		return &surfacev1.CouldNotRead{
			Retryable: limited(header),
			Message:   fmt.Sprintf("%s: GitHub answered with %d error(s): %s", asked, len(answer.Errors), transport.Bounded(answer.Errors[0].Message)),
		}
	}
	return decode(asked, answer.Data, into)
}
