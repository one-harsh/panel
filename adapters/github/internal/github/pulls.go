package github

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/one-harsh/panel/adapters/internal/transport"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

type PullRequest struct {
	Open        bool
	Head        surfacev1.Revision
	Target      string
	Description string
	// The repository's address in a browser.
	Web string

	number    int
	author    int64
	reviewers []int64
}

type user struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
}

func (c *Client) repository() string {
	return "/repos/" + url.PathEscape(c.owner) + "/" + url.PathEscape(c.name)
}

func (c *Client) PullRequest(ctx context.Context, number int) (PullRequest, error) {
	var got struct {
		State string  `json:"state"`
		Title string  `json:"title"`
		Body  *string `json:"body"`
		User  user    `json:"user"`
		Head  struct {
			SHA string `json:"sha"`
		} `json:"head"`
		Base struct {
			Ref  string `json:"ref"`
			Repo struct {
				URL string `json:"html_url"`
			} `json:"repo"`
		} `json:"base"`
		RequestedReviewers []user `json:"requested_reviewers"`
	}
	if err := c.call(ctx, http.MethodGet, fmt.Sprintf("%s/pulls/%d", c.repository(), number), nil, &got); err != nil {
		return PullRequest{}, err
	}
	pr := PullRequest{
		Open:   got.State == "open",
		Head:   surfacev1.Revision(got.Head.SHA),
		Target: got.Base.Ref,
		Web:    got.Base.Repo.URL,
		number: number,
		author: got.User.ID,
	}
	// The author's claim starts in the title, and a pull request may say no
	// more than that.
	pr.Description = got.Title
	if got.Body != nil && *got.Body != "" {
		pr.Description += "\n\n" + *got.Body
	}
	for _, reviewer := range got.RequestedReviewers {
		pr.reviewers = append(pr.reviewers, reviewer.ID)
	}
	return pr, nil
}

// The merge base is of the head with the target's tip as it is now, never
// with the base commit GitHub recorded when the pull request last moved.
// TODO: the live lane confirms compare's merge base matches git's for a
// target named with slashes, and that one commit per page keeps its answer
// small.
func (c *Client) MergeBase(ctx context.Context, target string, head surfacev1.Revision) (surfacev1.Revision, error) {
	segments := strings.Split(target, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	// In full, so that a tag of the same name never stands in for the branch.
	path := fmt.Sprintf("%s/compare/refs/heads/%s...%s", c.repository(), strings.Join(segments, "/"), url.PathEscape(string(head)))
	resolved, err := transport.Resolve(c.api, path, url.Values{"per_page": {"1"}})
	if err != nil {
		return "", err
	}
	compared := request{method: http.MethodGet, target: resolved}
	_, got, err := c.send(ctx, compared, nil)
	if err != nil {
		return "", err
	}
	var comparison struct {
		MergeBase struct {
			SHA string `json:"sha"`
		} `json:"merge_base_commit"`
	}
	if err := decode(compared, got, &comparison); err != nil {
		return "", err
	}
	if comparison.MergeBase.SHA == "" {
		return "", &surfacev1.CouldNotRead{Message: fmt.Sprintf("%s: GitHub named no merge base", compared)}
	}
	return surfacev1.Revision(comparison.MergeBase.SHA), nil
}

type comment struct {
	ID          int64     `json:"id"`
	NodeID      string    `json:"node_id"`
	User        user      `json:"user"`
	Association string    `json:"author_association"`
	Body        string    `json:"body"`
	CreatedAt   time.Time `json:"created_at"`
	URL         string    `json:"html_url"`
}

type reviewComment struct {
	comment
	InReplyTo   int64  `json:"in_reply_to_id"`
	Path        string `json:"path"`
	Line        *int   `json:"line"`
	StartLine   *int   `json:"start_line"`
	Side        string `json:"side"`
	StartSide   string `json:"start_side"`
	SubjectType string `json:"subject_type"`
}

type review struct {
	ID          int64              `json:"id"`
	NodeID      string             `json:"node_id"`
	User        user               `json:"user"`
	Association string             `json:"author_association"`
	Body        string             `json:"body"`
	Commit      surfacev1.Revision `json:"commit_id"`
	SubmittedAt *time.Time         `json:"submitted_at"`
}

// People's comments, never Panel's own: the conversation on the pull
// request, its line and file comments, and what each submitted review said.
func (c *Client) Discussion(ctx context.Context, pr PullRequest) ([]surfacev1.Comment, error) {
	var (
		conversation []comment
		lines        []reviewComment
	)
	if err := c.pages(ctx, fmt.Sprintf("%s/issues/%d/comments", c.repository(), pr.number), collect(&conversation)); err != nil {
		return nil, err
	}
	if err := c.pages(ctx, fmt.Sprintf("%s/pulls/%d/comments", c.repository(), pr.number), collect(&lines)); err != nil {
		return nil, err
	}
	reviews, err := c.reviews(ctx, pr.number)
	if err != nil {
		return nil, err
	}

	// TODO: GitHub drops a reviewer from the requested ones once they review,
	// so anyone who submitted a review counts as a requested reviewer.
	reviewers := map[int64]bool{}
	for _, id := range pr.reviewers {
		reviewers[id] = true
	}
	for _, r := range reviews {
		if r.SubmittedAt != nil {
			reviewers[r.User.ID] = true
		}
	}
	role := func(u user, association string) surfacev1.CommentRole {
		switch {
		case u.ID == pr.author:
			return surfacev1.CommentRoleAuthor
		case reviewers[u.ID]:
			return surfacev1.CommentRoleReviewer
		case association == "OWNER" || association == "MEMBER" || association == "COLLABORATOR":
			return surfacev1.CommentRoleMember
		}
		return surfacev1.CommentRoleOther
	}

	var discussion []surfacev1.Comment
	for _, said := range conversation {
		if said.User.ID != c.bot {
			discussion = append(discussion, surfacev1.Comment{
				ID: said.NodeID, Author: said.User.Login, Role: role(said.User, said.Association), Body: said.Body, At: said.CreatedAt,
			})
		}
	}
	roots := map[int64]string{}
	for _, said := range lines {
		roots[said.ID] = said.NodeID
	}
	for _, said := range lines {
		if said.User.ID == c.bot {
			continue
		}
		placed := surfacev1.Comment{
			ID: said.NodeID, Author: said.User.Login, Role: role(said.User, said.Association), Body: said.Body, At: said.CreatedAt,
			Anchor: said.anchor(),
		}
		root := said.ID
		if said.InReplyTo != 0 {
			root = said.InReplyTo
		}
		// TODO: a thread is named here by its first comment, and read_previous
		// must name it as publish's placements do.
		if thread, ok := roots[root]; ok {
			placed.Thread = &thread
		}
		discussion = append(discussion, placed)
	}
	for _, r := range reviews {
		if r.User.ID == c.bot || r.SubmittedAt == nil || strings.TrimSpace(r.Body) == "" {
			continue
		}
		discussion = append(discussion, surfacev1.Comment{
			ID: r.NodeID, Author: r.User.Login, Role: role(r.User, r.Association), Body: r.Body, At: *r.SubmittedAt,
		})
	}
	slices.SortStableFunc(discussion, func(a, b surfacev1.Comment) int { return a.At.Compare(b.At) })
	return discussion, nil
}

// An anchor's lines are on the head, so a comment on removed lines, or one
// left behind by a push, sits on its file.
func (said reviewComment) anchor() *surfacev1.Anchor {
	path := said.Path
	if said.SubjectType == "file" || said.Line == nil || said.Side != "RIGHT" {
		return &surfacev1.Anchor{Kind: surfacev1.AnchorKindFile, Path: &path}
	}
	end := *said.Line
	start := end
	if said.StartLine != nil && said.StartSide == "RIGHT" {
		start = *said.StartLine
	}
	return &surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: &path, StartLine: &start, EndLine: &end}
}
