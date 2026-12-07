package comment

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// GitLab posts merge request notes through the REST API v4: gitlab.com's
// (https://gitlab.com/api/v4) or a self-managed instance's ($CI_API_V4_URL).
// Project is the numeric id or the path (group/project).
type GitLab struct {
	API, Project string
	MR           int
	c            client
}

// NewGitLab returns a GitLab platform with a personal, project or group
// access token (scope api).
func NewGitLab(hc *http.Client, api, project string, mr int, token string) *GitLab {
	return &GitLab{API: strings.TrimSuffix(api, "/"), Project: project, MR: mr, c: client{http: hc, authHeader: "PRIVATE-TOKEN", authValue: token}}
}

func (g *GitLab) notes() string {
	return fmt.Sprintf("%s/projects/%s/merge_requests/%d/notes", g.API, url.PathEscape(g.Project), g.MR)
}

// List returns the merge request's notes, oldest first, without the system
// notes GitLab writes itself.
func (g *GitLab) List(ctx context.Context) ([]Comment, error) {
	var out []Comment
	for page := 1; ; page++ {
		var got []struct {
			ID     int64  `json:"id"`
			Body   string `json:"body"`
			System bool   `json:"system"`
		}
		if err := g.c.call(ctx, http.MethodGet, fmt.Sprintf("%s?per_page=%d&page=%d&sort=asc&order_by=created_at", g.notes(), perPage, page), nil, &got); err != nil {
			return nil, err
		}
		for _, n := range got {
			if !n.System {
				out = append(out, Comment{ID: strconv.FormatInt(n.ID, 10), Body: n.Body})
			}
		}
		if len(got) < perPage {
			return out, nil
		}
	}
}

// Create posts a note.
func (g *GitLab) Create(ctx context.Context, body string) error {
	return g.c.call(ctx, http.MethodPost, g.notes(), map[string]string{"body": body}, nil)
}

// Update edits a note.
func (g *GitLab) Update(ctx context.Context, c Comment, body string) error {
	return g.c.call(ctx, http.MethodPut, g.notes()+"/"+c.ID, map[string]string{"body": body}, nil)
}

// Delete deletes a note.
func (g *GitLab) Delete(ctx context.Context, c Comment) error {
	return g.c.call(ctx, http.MethodDelete, g.notes()+"/"+c.ID, nil, nil)
}

// CanHide is false: GitLab cannot minimize a note.
func (*GitLab) CanHide() bool { return false }

// Limit is the longest comment GitLab takes, in characters.
func (*GitLab) Limit() int { return 1000000 }

// Hide is not supported on GitLab; Post never calls it there.
func (*GitLab) Hide(context.Context, Comment) error {
	return fmt.Errorf("gitlab cannot hide notes")
}
