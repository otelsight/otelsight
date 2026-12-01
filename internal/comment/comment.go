// Package comment posts a otelsight report as a pull request comment on
// GitHub or a merge request note on GitLab, and finds the earlier one by the
// marker the report starts with, so one comment stays up to date.
package comment

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Behaviors: how an existing comment is replaced.
const (
	Update       = "update"         // edit the first marked comment, or post one
	New          = "new"            // always post a new comment
	DeleteAndNew = "delete-and-new" // delete every marked comment, then post
	HideAndNew   = "hide-and-new"   // hide every marked comment as outdated, then post
)

// Behaviors lists the behaviors, for help and errors.
var Behaviors = []string{Update, New, DeleteAndNew, HideAndNew}

// Comment is a comment or note on a pull or merge request.
type Comment struct {
	ID     string // the REST id
	NodeID string // the GraphQL id (GitHub)
	Body   string
}

// Platform is where the comments live.
type Platform interface {
	List(ctx context.Context) ([]Comment, error)
	Create(ctx context.Context, body string) error
	Update(ctx context.Context, c Comment, body string) error
	Delete(ctx context.Context, c Comment) error
	Hide(ctx context.Context, c Comment) error
	CanHide() bool
}

// Marker is the first line of a report, when it is an HTML comment: the
// mark that finds the report's earlier comments.
func Marker(body string) (string, error) {
	first, _, _ := strings.Cut(body, "\n")
	first = strings.TrimSpace(first)
	if !strings.HasPrefix(first, "<!--") || !strings.HasSuffix(first, "-->") {
		return "", errors.New("the report does not start with a <!-- marker --> line: write it with otelsight report or diff --format markdown")
	}
	return first, nil
}

// Post publishes body by behavior and logs what it did to log.
func Post(ctx context.Context, p Platform, body, behavior string, log io.Writer) error {
	marker, err := Marker(body)
	if err != nil {
		return err
	}
	switch behavior {
	case Update, New, DeleteAndNew:
	case HideAndNew:
		if !p.CanHide() {
			return fmt.Errorf("behavior %s: this platform cannot hide comments; want %s, %s or %s", behavior, Update, New, DeleteAndNew)
		}
	default:
		return fmt.Errorf("behavior %q: want %s", behavior, strings.Join(Behaviors, ", "))
	}
	var marked []Comment
	if behavior != New {
		all, err := p.List(ctx)
		if err != nil {
			return fmt.Errorf("list comments: %w", err)
		}
		for _, c := range all {
			if strings.HasPrefix(c.Body, marker) {
				marked = append(marked, c)
			}
		}
	}
	switch behavior {
	case Update:
		if len(marked) > 0 {
			if err := p.Update(ctx, marked[0], body); err != nil {
				return fmt.Errorf("update comment %s: %w", marked[0].ID, err)
			}
			fmt.Fprintf(log, "updated comment %s\n", marked[0].ID)
			return nil
		}
	case DeleteAndNew:
		for _, c := range marked {
			if err := p.Delete(ctx, c); err != nil {
				return fmt.Errorf("delete comment %s: %w", c.ID, err)
			}
			fmt.Fprintf(log, "deleted comment %s\n", c.ID)
		}
	case HideAndNew:
		for _, c := range marked {
			if err := p.Hide(ctx, c); err != nil {
				return fmt.Errorf("hide comment %s: %w", c.ID, err)
			}
			fmt.Fprintf(log, "hid comment %s\n", c.ID)
		}
	}
	if err := p.Create(ctx, body); err != nil {
		return fmt.Errorf("post comment: %w", err)
	}
	fmt.Fprintln(log, "posted a comment")
	return nil
}

// client calls a JSON REST API with one auth header.
type client struct {
	http       *http.Client
	authHeader string
	authValue  string
}

// call sends in (when not nil) as JSON and decodes the answer into out
// (when not nil). Errors name the method, the URL path and the status, and
// never the token.
func (c client) call(ctx context.Context, method, url string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in) // maps and strings always encode
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return err
	}
	req.Header.Set(c.authHeader, c.authValue)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, req.URL.Path, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %s%s", method, req.URL.Path, res.Status, apiMessage(b))
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			return fmt.Errorf("%s %s: %w", method, req.URL.Path, err)
		}
	}
	return nil
}

// apiMessage is the message an API error answer carries, if any.
func apiMessage(b []byte) string {
	var m struct {
		Message any `json:"message"`
		Error   any `json:"error"`
	}
	if json.Unmarshal(b, &m) != nil {
		return ""
	}
	for _, v := range []any{m.Message, m.Error} {
		if v != nil {
			s := fmt.Sprint(v)
			if len(s) > 200 {
				s = s[:200]
			}
			return ": " + s
		}
	}
	return ""
}

// perPage is the page size of list calls; a shorter page is the last.
const perPage = 100
