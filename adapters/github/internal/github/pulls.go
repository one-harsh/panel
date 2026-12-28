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
	// Opened by the App itself.
	Own bool

	number int
	author int64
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
		Own:    got.User.ID == c.bot,
	}
	// The author's claim starts in the title, and a pull request may say no
	// more than that.
	pr.Description = got.Title
	if got.Body != nil && *got.Body != "" {
		pr.Description += "\n\n" + *got.Body
	}
	return pr, nil
}

// The merge base is of the head with the target's tip as it is now, never
// with the base commit GitHub recorded when the pull request last moved.
// TODO: the live lane confirms compare's merge base matches git's for a
// target named with slashes, and that one commit per page keeps its answer
// small.
func (c *Client) MergeBase(ctx context.Context, target string, head surfacev1.Revision) (surfacev1.Revision, error) {
	// In full, so that a tag of the same name never stands in for the branch.
	path := fmt.Sprintf("%s/compare/refs/heads/%s...%s", c.repository(), escapedBranch(target), url.PathEscape(string(head)))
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
	ID        int64     `json:"id"`
	NodeID    string    `json:"node_id"`
	User      user      `json:"user"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
	URL       string    `json:"html_url"`
}

type reviewComment struct {
	comment
	InReplyTo   int64  `json:"in_reply_to_id"`
	Review      int64  `json:"pull_request_review_id"`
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
	Body        string             `json:"body"`
	Commit      surfacev1.Revision `json:"commit_id"`
	State       string             `json:"state"`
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

	var discussion []surfacev1.Comment
	roles := map[user]surfacev1.Role{}
	add := func(by user, comment surfacev1.Comment) error {
		role, known := roles[by]
		if !known {
			var err error
			if role, err = c.Role(ctx, pr, Account(by)); err != nil {
				return err
			}
			roles[by] = role
		}
		comment.Author, comment.Role = by.Login, role
		discussion = append(discussion, comment)
		return nil
	}
	for _, said := range conversation {
		if said.User.ID == c.bot {
			continue
		}
		if err := add(said.User, surfacev1.Comment{ID: said.NodeID, Body: said.Body, At: said.CreatedAt}); err != nil {
			return nil, err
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
		placed := surfacev1.Comment{ID: said.NodeID, Body: said.Body, At: said.CreatedAt, Anchor: said.anchor()}
		root := said.ID
		if said.InReplyTo != 0 {
			root = said.InReplyTo
		}
		// TODO: a thread is named here by its first comment, and read_previous
		// must name it as publish's placements do.
		if thread, ok := roots[root]; ok {
			placed.Thread = &thread
		}
		if err := add(said.User, placed); err != nil {
			return nil, err
		}
	}
	for _, r := range reviews {
		if r.User.ID == c.bot || r.SubmittedAt == nil || strings.TrimSpace(r.Body) == "" {
			continue
		}
		if err := add(r.User, surfacev1.Comment{ID: r.NodeID, Body: r.Body, At: *r.SubmittedAt}); err != nil {
			return nil, err
		}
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
