package dora

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// GitHub reads delivery workflow runs and change start times from the
// GitHub REST API. Start times are cached: a commit's history never changes.
type GitHub struct {
	BaseURL  string // https://api.github.com
	Repo     string // owner/name
	Workflow string // workflow file name, e.g. ci-cd.yml
	Token    string
	HTTP     *http.Client

	starts map[string]time.Time
}

type workflowRuns struct {
	Runs []struct {
		HeadSHA    string    `json:"head_sha"`
		Conclusion string    `json:"conclusion"`
		CreatedAt  time.Time `json:"created_at"`
		UpdatedAt  time.Time `json:"updated_at"`
	} `json:"workflow_runs"`
}

type gitCommit struct {
	Commit struct {
		Author struct {
			Date time.Time `json:"date"`
		} `json:"author"`
	} `json:"commit"`
}

type pullRequest struct {
	Number int `json:"number"`
}

// Runs returns the completed push runs of the workflow on main since a time.
// Cancelled and skipped runs are not deployments and are dropped.
func (g *GitHub) Runs(ctx context.Context, since time.Time) ([]Run, error) {
	q := url.Values{
		"branch":   {"main"},
		"event":    {"push"},
		"status":   {"completed"},
		"per_page": {"100"},
		"created":  {">=" + since.UTC().Format("2006-01-02")},
	}
	var runs []Run
	for page := 1; page <= 10; page++ {
		q.Set("page", fmt.Sprint(page))
		var body workflowRuns
		path := fmt.Sprintf("/repos/%s/actions/workflows/%s/runs?%s", g.Repo, g.Workflow, q.Encode())
		if err := g.get(ctx, path, &body); err != nil {
			return nil, err
		}
		for _, r := range body.Runs {
			switch r.Conclusion {
			case "success", "failure":
				runs = append(runs, Run{SHA: r.HeadSHA, Success: r.Conclusion == "success",
					CreatedAt: r.CreatedAt, FinishedAt: r.UpdatedAt})
			}
		}
		if len(body.Runs) < 100 {
			break
		}
	}
	return runs, nil
}

// LeadStarts returns, for each SHA, when the change began: the date of the
// first commit of the pull request that brought it to main, or the commit's
// own date for a direct push.
func (g *GitHub) LeadStarts(ctx context.Context, shas []string) (map[string]time.Time, error) {
	if g.starts == nil {
		g.starts = map[string]time.Time{}
	}
	out := make(map[string]time.Time, len(shas))
	for _, sha := range shas {
		if t, ok := g.starts[sha]; ok {
			out[sha] = t
			continue
		}
		t, err := g.leadStart(ctx, sha)
		if err != nil {
			return nil, err
		}
		g.starts[sha] = t
		out[sha] = t
	}
	return out, nil
}

func (g *GitHub) leadStart(ctx context.Context, sha string) (time.Time, error) {
	var prs []pullRequest
	if err := g.get(ctx, fmt.Sprintf("/repos/%s/commits/%s/pulls", g.Repo, sha), &prs); err != nil {
		return time.Time{}, err
	}
	if len(prs) > 0 {
		var commits []gitCommit
		path := fmt.Sprintf("/repos/%s/pulls/%d/commits?per_page=1", g.Repo, prs[0].Number)
		if err := g.get(ctx, path, &commits); err != nil {
			return time.Time{}, err
		}
		if len(commits) > 0 {
			return commits[0].Commit.Author.Date, nil
		}
	}
	var c gitCommit
	if err := g.get(ctx, fmt.Sprintf("/repos/%s/commits/%s", g.Repo, sha), &c); err != nil {
		return time.Time{}, err
	}
	return c.Commit.Author.Date, nil
}

func (g *GitHub) get(ctx context.Context, path string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(g.BaseURL, "/")+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if g.Token != "" {
		req.Header.Set("Authorization", "Bearer "+g.Token)
	}
	client := g.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", path, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}
