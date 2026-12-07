package comment

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// GitHub posts on a pull request through the REST API (issue comments) and
// hides through GraphQL. API is https://api.github.com, or a GitHub
// Enterprise Server's /api/v3; GraphQL defaults from it.
type GitHub struct {
	API, GraphQL, Repo string
	PR                 int
	c                  client
}

// NewGitHub returns a GitHub platform with token.
func NewGitHub(hc *http.Client, api, graphql, repo string, pr int, token string) *GitHub {
	api = strings.TrimSuffix(api, "/")
	if graphql == "" {
		graphql = api + "/graphql"
		if base, ok := strings.CutSuffix(api, "/api/v3"); ok {
			graphql = base + "/api/graphql"
		}
	}
	return &GitHub{API: api, GraphQL: graphql, Repo: repo, PR: pr, c: client{http: hc, authHeader: "Authorization", authValue: "Bearer " + token}}
}

func (g *GitHub) comments() string {
	return fmt.Sprintf("%s/repos/%s/issues/%d/comments", g.API, g.Repo, g.PR)
}

func (g *GitHub) comment(id string) string {
	return fmt.Sprintf("%s/repos/%s/issues/comments/%s", g.API, g.Repo, id)
}

// List returns every comment of the pull request, oldest first.
func (g *GitHub) List(ctx context.Context) ([]Comment, error) {
	var out []Comment
	for page := 1; ; page++ {
		var got []struct {
			ID     int64  `json:"id"`
			NodeID string `json:"node_id"`
			Body   string `json:"body"`
		}
		if err := g.c.call(ctx, http.MethodGet, fmt.Sprintf("%s?per_page=%d&page=%d", g.comments(), perPage, page), nil, &got); err != nil {
			return nil, err
		}
		for _, c := range got {
			out = append(out, Comment{ID: strconv.FormatInt(c.ID, 10), NodeID: c.NodeID, Body: c.Body})
		}
		if len(got) < perPage {
			return out, nil
		}
	}
}

// Create posts a comment.
func (g *GitHub) Create(ctx context.Context, body string) error {
	return g.c.call(ctx, http.MethodPost, g.comments(), map[string]string{"body": body}, nil)
}

// Update edits a comment.
func (g *GitHub) Update(ctx context.Context, c Comment, body string) error {
	return g.c.call(ctx, http.MethodPatch, g.comment(c.ID), map[string]string{"body": body}, nil)
}

// Delete deletes a comment.
func (g *GitHub) Delete(ctx context.Context, c Comment) error {
	return g.c.call(ctx, http.MethodDelete, g.comment(c.ID), nil, nil)
}

// CanHide is true: GitHub minimizes comments as outdated.
func (*GitHub) CanHide() bool { return true }

// Limit is the longest comment GitHub takes, in characters.
func (*GitHub) Limit() int { return 65536 }

// Hide minimizes a comment as outdated.
func (g *GitHub) Hide(ctx context.Context, c Comment) error {
	var res struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	q := map[string]any{
		"query":     `mutation($id: ID!) { minimizeComment(input: {subjectId: $id, classifier: OUTDATED}) { clientMutationId } }`,
		"variables": map[string]string{"id": c.NodeID},
	}
	if err := g.c.call(ctx, http.MethodPost, g.GraphQL, q, &res); err != nil {
		return err
	}
	if len(res.Errors) > 0 {
		return errors.New("graphql: " + res.Errors[0].Message)
	}
	return nil
}
