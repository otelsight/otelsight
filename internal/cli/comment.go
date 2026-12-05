package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/otelsight/otelsight/internal/comment"
)

type commentFlags struct {
	path, behavior, apiURL, graphqlURL string
	repo, project                      string
	pr, mr                             int
}

// commentHTTP is the client comment calls the APIs with.
var commentHTTP = &http.Client{Timeout: 30 * time.Second}

func newComment() *cobra.Command {
	var f commentFlags
	cmd := &cobra.Command{
		Use:   "comment github|gitlab --path <report.md>",
		Short: "Post a report as a pull request comment (GitHub) or a merge request note (GitLab), and keep one up to date",
		Long: "Comment posts a report written by otelsight report (or diff --format markdown). The report's first line,\n" +
			"<!-- otelsight-diff -->, finds the comments it posted before, so --behavior update edits one comment on every push.\n\n" +
			"github: the token is $GITHUB_TOKEN or $GH_TOKEN (pull-requests: write). --repo defaults to $GITHUB_REPOSITORY,\n" +
			"  --pr to the pull request of $GITHUB_EVENT_PATH, --api-url to $GITHUB_API_URL (GitHub Enterprise Server works).\n" +
			"gitlab: the token is $GITLAB_TOKEN (a project, group or personal access token with the api scope).\n" +
			"  --project defaults to $CI_PROJECT_ID, --merge-request to $CI_MERGE_REQUEST_IID, --api-url to $CI_API_V4_URL\n" +
			"  (self-managed GitLab works). GitLab cannot hide notes: hide-and-new is github only.\n" +
			"Exit codes: 0 ok, 2 usage, token or API error.",
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"github", "gitlab"},
		RunE:      func(cmd *cobra.Command, args []string) error { return doComment(cmd, args[0], f) },
	}
	fl := cmd.Flags()
	fl.StringVar(&f.path, "path", "", "the report to post (required)")
	fl.StringVar(&f.behavior, "behavior", comment.Update, "update, new, delete-and-new or hide-and-new (github)")
	fl.StringVar(&f.apiURL, "api-url", "", "REST API base URL (default: $GITHUB_API_URL or $CI_API_V4_URL, else the public service)")
	fl.StringVar(&f.graphqlURL, "graphql-url", "", "github: GraphQL URL, for hide-and-new (default: $GITHUB_GRAPHQL_URL, else from --api-url)")
	fl.StringVar(&f.repo, "repo", "", "github: owner/name (default: $GITHUB_REPOSITORY)")
	fl.IntVar(&f.pr, "pr", 0, "github: pull request number (default: from $GITHUB_EVENT_PATH)")
	fl.StringVar(&f.project, "project", "", "gitlab: project ID or path (default: $CI_PROJECT_ID)")
	fl.IntVar(&f.mr, "merge-request", 0, "gitlab: merge request IID (default: $CI_MERGE_REQUEST_IID)")
	return cmd
}

func doComment(cmd *cobra.Command, provider string, f commentFlags) error {
	if f.path == "" {
		return usage(errors.New("--path is required"))
	}
	body, err := os.ReadFile(f.path)
	if err != nil {
		return usage(err)
	}
	var p comment.Platform
	switch provider {
	case "github":
		token := first(os.Getenv("GITHUB_TOKEN"), os.Getenv("GH_TOKEN"))
		repo := first(f.repo, os.Getenv("GITHUB_REPOSITORY"))
		pr := f.pr
		if pr == 0 {
			if pr, err = eventPR(os.Getenv("GITHUB_EVENT_PATH")); err != nil {
				return usage(err)
			}
		}
		switch {
		case token == "":
			return usage(errors.New("github: set $GITHUB_TOKEN (or $GH_TOKEN) to a token that can write pull request comments"))
		case repo == "":
			return usage(errors.New("github: pass --repo owner/name, or run in GitHub Actions ($GITHUB_REPOSITORY)"))
		case pr == 0:
			return usage(errors.New("github: pass --pr, or run on a pull_request event ($GITHUB_EVENT_PATH)"))
		}
		api := first(f.apiURL, os.Getenv("GITHUB_API_URL"), "https://api.github.com")
		p = comment.NewGitHub(commentHTTP, api, first(f.graphqlURL, os.Getenv("GITHUB_GRAPHQL_URL")), repo, pr, token)
	case "gitlab":
		token := os.Getenv("GITLAB_TOKEN")
		project := first(f.project, os.Getenv("CI_PROJECT_ID"))
		mr := f.mr
		if mr == 0 {
			mr, _ = strconv.Atoi(os.Getenv("CI_MERGE_REQUEST_IID"))
		}
		switch {
		case token == "":
			return usage(errors.New("gitlab: set $GITLAB_TOKEN to an access token with the api scope (a masked CI/CD variable)"))
		case project == "":
			return usage(errors.New("gitlab: pass --project, or run in GitLab CI ($CI_PROJECT_ID)"))
		case mr == 0:
			return usage(errors.New("gitlab: pass --merge-request, or run in a merge request pipeline ($CI_MERGE_REQUEST_IID)"))
		}
		api := first(f.apiURL, os.Getenv("CI_API_V4_URL"), "https://gitlab.com/api/v4")
		p = comment.NewGitLab(commentHTTP, api, project, mr, token)
	default:
		return usage(fmt.Errorf("provider %q: want github or gitlab", provider))
	}
	if err := comment.Post(cmd.Context(), p, string(body), f.behavior, cmd.OutOrStdout()); err != nil {
		return usage(fmt.Errorf("%s: %w", provider, err))
	}
	return nil
}

// eventPR reads the pull request number of a GitHub Actions event file; 0
// when there is no file or no pull request.
func eventPR(path string) (int, error) {
	if path == "" {
		return 0, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("github: event file: %w", err)
	}
	var ev struct {
		PullRequest struct {
			Number int `json:"number"`
		} `json:"pull_request"`
	}
	if err := json.Unmarshal(b, &ev); err != nil {
		return 0, fmt.Errorf("github: event file: %w", err)
	}
	return ev.PullRequest.Number, nil
}

// first is the first non-empty string.
func first(vals ...string) string {
	for _, v := range vals {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}
