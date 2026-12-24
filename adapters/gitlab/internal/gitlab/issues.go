package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/one-harsh/panel/adapters/internal/transport"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// The lowest role that sees all of a project's issues. For a lower role, GitLab
// leaves out confidential issues without saying so.
// https://docs.gitlab.com/user/project/issues/confidential_issues/#who-can-see-confidential-issues
const Planner = 15

// The role of the token's user on a project, including an inherited one. It is 0
// if the user is not a member.
// https://docs.gitlab.com/api/project_members/#retrieve-a-member-of-a-project
func (c *Client) Role(ctx context.Context, project string) (int, error) {
	var user struct {
		ID int64 `json:"id"`
	}
	if err := c.get(ctx, "/user", nil, &user); err != nil {
		return 0, err
	}
	var member struct {
		Level int `json:"access_level"`
	}
	err := c.get(ctx, fmt.Sprintf("/projects/%s/members/all/%d", url.PathEscape(project), user.ID), nil, &member)
	var none *surfacev1.NotThisAdapters
	if err != nil && !errors.As(err, &none) {
		return 0, err
	}
	return member.Level, nil
}

// Whether people who can read the project's merge requests cannot read its
// issues. If GitLab does not give the issues' access level, the answer is yes.
// https://docs.gitlab.com/api/projects/#retrieve-a-project
func (c *Client) IssuesRestricted(ctx context.Context, project string) (bool, error) {
	var got struct {
		Visibility    string `json:"visibility"`
		Issues        string `json:"issues_access_level"`
		MergeRequests string `json:"merge_requests_access_level"`
	}
	if err := c.get(ctx, "/projects/"+url.PathEscape(project), nil, &got); err != nil {
		return false, err
	}
	membersOnly := got.Visibility == "private" || got.MergeRequests == "private"
	return !membersOnly && got.Issues != "enabled", nil
}

type Issue struct {
	surfacev1.Issue
	// GitLab marks it confidential, or does not say that it is not.
	Confidential bool
	// The issue is in another project than the merge request.
	Elsewhere bool
	// The issue is in an external tracker such as Jira. GitLab gives only its name
	// and title.
	External bool
}

// Only the issues that merging closes. Mentioned issues are left out, because
// anyone who can comment can mention one.
// https://docs.gitlab.com/api/merge_requests/#list-issues-that-close-on-merge
func (c *Client) ClosingIssues(ctx context.Context, project string, iid int) ([]Issue, error) {
	path := fmt.Sprintf("/projects/%s/merge_requests/%d/closes_issues", url.PathEscape(project), iid)
	first, err := transport.Resolve(c.api, path, url.Values{"per_page": {"100"}})
	if err != nil {
		return nil, err
	}
	var issues []Issue
	err = transport.Pages(first, func(page *url.URL) (http.Header, error) {
		var closing []closingIssue
		header, err := c.ask(ctx, page, &closing)
		for _, issue := range closing {
			issues = append(issues, c.issue(project, issue))
		}
		return header, err
	})
	if err != nil {
		return nil, err
	}
	return issues, nil
}

type closingIssue struct {
	// A number for a GitLab issue, or a name such as SHOP-12 for an external one.
	ID           json.RawMessage `json:"id"`
	IID          int             `json:"iid"`
	ProjectID    int64           `json:"project_id"`
	Title        string          `json:"title"`
	Description  string          `json:"description"`
	Confidential *bool           `json:"confidential"`
	WebURL       string          `json:"web_url"`
}

func (c *Client) issue(project string, got closingIssue) Issue {
	if got.IID == 0 && got.ProjectID == 0 && got.Confidential == nil {
		var name string
		if json.Unmarshal(got.ID, &name) != nil {
			name = string(got.ID)
		}
		return Issue{Issue: surfacev1.Issue{Reference: name, Title: got.Title}, External: true}
	}
	issue := Issue{
		Issue:        surfacev1.Issue{Reference: "#" + strconv.Itoa(got.IID), Title: got.Title, Body: got.Description},
		Confidential: got.Confidential == nil || *got.Confidential,
		Elsewhere:    strconv.FormatInt(got.ProjectID, 10) != project,
	}
	if issue.Elsewhere {
		issue.Reference = c.projectPath(got.WebURL) + issue.Reference
	}
	return issue
}

// The project in an issue's page, such as https://gitlab.com/group/project/-/issues/6.
func (c *Client) projectPath(page string) string {
	at, err := url.Parse(page)
	if err != nil {
		return ""
	}
	path, _, _ := strings.Cut(at.Path, "/-/")
	return strings.Trim(strings.TrimPrefix(path, strings.TrimSuffix(c.api.Path, "/api/v4")), "/")
}
