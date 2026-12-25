package gitops

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Edit sets one dotted key in a YAML file.
type Edit struct {
	Key   string // e.g. resources.limits.memory
	Value string
}

// Request is everything needed to open one pull request.
type Request struct {
	Repository string // owner/name
	BaseBranch string
	Branch     string // head branch, deterministic per incident
	Path       string // file to edit, relative to the repo root
	Edits      []Edit
	Title      string
	Body       string
	Token      string
	// Labels are added to the pull request. Failing to add them is not an error.
	Labels []string
}

// Result describes the pull request.
type Result struct {
	URL string
	// AlreadyOpen is true when an open pull request for the same branch
	// existed, so nothing new was pushed.
	AlreadyOpen bool
}

// Opener opens pull requests.
type Opener interface {
	Open(ctx context.Context, req Request) (Result, error)
}

// GitHub opens pull requests through the GitHub REST API. It only needs a
// token with contents and pull-requests write on one repository.
type GitHub struct {
	// BaseURL is https://api.github.com unless set (tests, GitHub Enterprise).
	BaseURL string
	Client  *http.Client
}

// NewGitHub returns a GitHub opener for api.github.com.
func NewGitHub() *GitHub {
	return &GitHub{BaseURL: "https://api.github.com", Client: &http.Client{Timeout: 15 * time.Second}}
}

var _ Opener = (*GitHub)(nil)

// keySHA is the field GitHub uses for commit and file hashes.
const keySHA = "sha"

// Open creates the branch, commits the edited file and opens the pull
// request. If an open pull request already exists for the branch, it returns
// it without changing anything.
func (g *GitHub) Open(ctx context.Context, req Request) (Result, error) {
	owner, _, ok := strings.Cut(req.Repository, "/")
	if !ok {
		return Result{}, fmt.Errorf("repository %q is not owner/name", req.Repository)
	}
	repo := "/repos/" + req.Repository

	// 1. Already open?
	var open []struct {
		HTMLURL string `json:"html_url"`
		Number  int    `json:"number"`
	}
	q := url.Values{"state": {"open"}, "head": {owner + ":" + req.Branch}}
	if err := g.do(ctx, req.Token, http.MethodGet, repo+"/pulls?"+q.Encode(), nil, &open); err != nil {
		return Result{}, fmt.Errorf("list pull requests: %w", err)
	}
	if len(open) > 0 {
		empty, err := g.isEmpty(ctx, req.Token, repo, open[0].Number)
		if err != nil || !empty {
			return Result{URL: open[0].HTMLURL, AlreadyOpen: true}, err
		}
		// Merging it would change nothing: close it and open a real one.
		if err := g.do(ctx, req.Token, http.MethodPatch, fmt.Sprintf("%s/pulls/%d", repo, open[0].Number),
			map[string]string{"state": "closed"}, nil); err != nil {
			return Result{}, fmt.Errorf("close the empty pull request %s: %w", open[0].HTMLURL, err)
		}
	}

	// 2. Base branch head.
	var ref struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if err := g.do(ctx, req.Token, http.MethodGet, repo+"/git/ref/heads/"+req.BaseBranch, nil, &ref); err != nil {
		return Result{}, fmt.Errorf("read base branch %s: %w", req.BaseBranch, err)
	}

	// 3. Current file on the base branch.
	var file struct {
		SHA     string `json:"sha"`
		Content string `json:"content"`
	}
	contentsPath := repo + "/contents/" + req.Path
	baseFile := contentsPath + "?ref=" + url.QueryEscape(req.BaseBranch)
	if err := g.do(ctx, req.Token, http.MethodGet, baseFile, nil, &file); err != nil {
		return Result{}, fmt.Errorf("read %s: %w", req.Path, err)
	}
	src, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(file.Content, "\n", ""))
	if err != nil {
		return Result{}, fmt.Errorf("decode %s: %w", req.Path, err)
	}
	original := src
	for _, e := range req.Edits {
		if src, _, err = SetValue(src, e.Key, e.Value); err != nil {
			return Result{}, fmt.Errorf("edit %s in %s: %w", e.Key, req.Path, err)
		}
	}

	if bytes.Equal(src, original) {
		return Result{}, ErrNoChange
	}

	// 4. Branch (a leftover branch from a closed or merged PR is reused).
	err = g.do(ctx, req.Token, http.MethodPost, repo+"/git/refs",
		map[string]string{"ref": "refs/heads/" + req.Branch, keySHA: ref.Object.SHA}, nil)
	if err != nil {
		// 422 means the branch already exists; anything else is a real error.
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusUnprocessableEntity {
			return Result{}, fmt.Errorf("create branch %s: %w", req.Branch, err)
		}
		// Its old commits may conflict with the base branch: start again from the base.
		if err := g.do(ctx, req.Token, http.MethodPatch, repo+"/git/refs/heads/"+req.Branch,
			map[string]any{keySHA: ref.Object.SHA, "force": true}, nil); err != nil {
			return Result{}, fmt.Errorf("reset branch %s: %w", req.Branch, err)
		}
	}

	// 5. Commit.
	commit := map[string]string{
		"message": req.Title,
		"content": base64.StdEncoding.EncodeToString(src),
		keySHA:    file.SHA,
		"branch":  req.Branch,
	}
	if err := g.do(ctx, req.Token, http.MethodPut, contentsPath, commit, nil); err != nil {
		return Result{}, fmt.Errorf("commit %s: %w", req.Path, err)
	}

	// 6. Pull request.
	var pr struct {
		HTMLURL string `json:"html_url"`
		Number  int    `json:"number"`
	}
	body := map[string]string{"title": req.Title, "head": req.Branch, "base": req.BaseBranch, "body": req.Body}
	if err := g.do(ctx, req.Token, http.MethodPost, repo+"/pulls", body, &pr); err != nil {
		return Result{}, fmt.Errorf("open pull request: %w", err)
	}
	if len(req.Labels) > 0 {
		// The pull request matters, its label does not.
		_ = g.do(ctx, req.Token, http.MethodPost, fmt.Sprintf("%s/issues/%d/labels", repo, pr.Number),
			map[string][]string{"labels": req.Labels}, nil)
	}
	return Result{URL: pr.HTMLURL}, nil
}

// ErrNoChange means that the base branch already has the proposed values.
var ErrNoChange = errors.New("the base branch already has this change")

// isEmpty reports whether a pull request changes no file.
func (g *GitHub) isEmpty(ctx context.Context, token, repo string, number int) (bool, error) {
	var pr struct {
		ChangedFiles int `json:"changed_files"`
	}
	if err := g.do(ctx, token, http.MethodGet, fmt.Sprintf("%s/pulls/%d", repo, number), nil, &pr); err != nil {
		return false, fmt.Errorf("read pull request %d: %w", number, err)
	}
	return pr.ChangedFiles == 0, nil
}

// APIError is a non-2xx answer from GitHub.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("github: %d %s", e.Status, e.Message) }

func (g *GitHub) do(ctx context.Context, token, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(g.BaseURL, "/")+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Authorization", "Bearer "+token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := g.Client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&e)
		return &APIError{Status: resp.StatusCode, Message: e.Message}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
