package gitops_test

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/SamyBaouche/neuroops/pkg/gitops"
)

// fakeGitHub implements the handful of endpoints the opener uses.
type fakeGitHub struct {
	mu          sync.Mutex
	openPRs     []string
	branchTaken bool
	reset       map[string]any
	emptyPR     bool   // the open pull request changes nothing
	closed      bool   // it was closed
	memory      string // the value on the base branch, 256Mi by default
	committed   string
	prBody      map[string]string
	calls       []string
}

func (f *fakeGitHub) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, r.Method+" "+r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/infra/pulls":
			var out []map[string]any
			for _, u := range f.openPRs {
				out = append(out, map[string]any{"html_url": u, "number": 3})
			}
			reply(out)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/infra/pulls/3":
			files := 1
			if f.emptyPR {
				files = 0
			}
			reply(map[string]int{"changed_files": files})
		case r.Method == http.MethodPatch && r.URL.Path == "/repos/acme/infra/pulls/3":
			f.closed = true
			reply(map[string]any{})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/infra/git/ref/heads/main":
			reply(map[string]any{"object": map[string]string{"sha": "base123"}})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/infra/contents/charts/api/values.yaml":
			values := "resources:\n  limits:\n    memory: " + cmp.Or(f.memory, "256Mi") + "\n"
			content := base64.StdEncoding.EncodeToString([]byte(values))
			reply(map[string]string{"sha": "file-" + r.URL.Query().Get("ref"), "content": content})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/infra/git/refs":
			if f.branchTaken {
				w.WriteHeader(http.StatusUnprocessableEntity)
				reply(map[string]string{"message": "Reference already exists"})
				return
			}
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPatch &&
			r.URL.Path == "/repos/acme/infra/git/refs/heads/neuroops/oomkill-demo-api-api":
			_ = json.NewDecoder(r.Body).Decode(&f.reset)
			reply(map[string]any{})
		case r.Method == http.MethodPut && r.URL.Path == "/repos/acme/infra/contents/charts/api/values.yaml":
			var in map[string]string
			_ = json.NewDecoder(r.Body).Decode(&in)
			b, _ := base64.StdEncoding.DecodeString(in["content"])
			f.committed = in["sha"] + "|" + string(b)
			reply(map[string]any{})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/infra/pulls":
			_ = json.NewDecoder(r.Body).Decode(&f.prBody)
			w.WriteHeader(http.StatusCreated)
			reply(map[string]string{"html_url": "https://github.com/acme/infra/pull/7"})
		default:
			t.Errorf("unexpected call %s %s", r.Method, r.URL.String())
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func request() gitops.Request {
	return gitops.Request{
		Repository: "acme/infra",
		BaseBranch: "main",
		Branch:     "neuroops/oomkill-demo-api-api",
		Path:       "charts/api/values.yaml",
		Edits:      []gitops.Edit{{Key: "resources.limits.memory", Value: "384Mi"}},
		Title:      "Raise api memory limit",
		Body:       "Because OOMKilled",
		Token:      "tok",
	}
}

func open(t *testing.T, f *fakeGitHub) gitops.Result {
	t.Helper()
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()
	g := gitops.NewGitHub()
	g.BaseURL = srv.URL
	res, err := g.Open(context.Background(), request())
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestOpenCreatesBranchCommitAndPR(t *testing.T) {
	f := &fakeGitHub{}
	res := open(t, f)
	if res.URL != "https://github.com/acme/infra/pull/7" || res.AlreadyOpen {
		t.Fatalf("result = %+v", res)
	}
	if !strings.HasPrefix(f.committed, "file-main|") || !strings.Contains(f.committed, "memory: 384Mi") {
		t.Errorf("committed = %q", f.committed)
	}
	if f.prBody["head"] != "neuroops/oomkill-demo-api-api" || f.prBody["base"] != "main" {
		t.Errorf("pr body = %v", f.prBody)
	}
}

func TestOpenReturnsTheExistingPR(t *testing.T) {
	f := &fakeGitHub{openPRs: []string{"https://github.com/acme/infra/pull/3"}}
	res := open(t, f)
	if !res.AlreadyOpen || res.URL != "https://github.com/acme/infra/pull/3" {
		t.Fatalf("result = %+v", res)
	}
	if len(f.calls) != 2 || f.closed {
		t.Errorf("nothing should be pushed when a PR is open, calls = %v", f.calls)
	}
}

// Seen on EKS: an empty pull request was handed out again for the next failure.
func TestOpenReplacesAnEmptyPR(t *testing.T) {
	f := &fakeGitHub{openPRs: []string{"https://github.com/acme/infra/pull/3"}, emptyPR: true, branchTaken: true}
	res := open(t, f)
	if !f.closed || res.AlreadyOpen || res.URL != "https://github.com/acme/infra/pull/7" {
		t.Errorf("closed = %v, result = %+v", f.closed, res)
	}
	if !strings.Contains(f.committed, "memory: 384Mi") {
		t.Errorf("committed = %q", f.committed)
	}
}

func TestOpenDoesNothingWhenAlreadyFixed(t *testing.T) {
	f := &fakeGitHub{memory: "384Mi"}
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()
	g := gitops.NewGitHub()
	g.BaseURL = srv.URL
	if _, err := g.Open(context.Background(), request()); !errors.Is(err, gitops.ErrNoChange) {
		t.Errorf("err = %v, want ErrNoChange", err)
	}
	if f.committed != "" || f.prBody != nil {
		t.Errorf("nothing should be pushed: %q, %v", f.committed, f.prBody)
	}
}

func TestOpenResetsALeftoverBranch(t *testing.T) {
	f := &fakeGitHub{branchTaken: true}
	open(t, f)
	if f.reset["sha"] != "base123" || f.reset["force"] != true {
		t.Errorf("the branch should start again from the base, got %v", f.reset)
	}
	if !strings.HasPrefix(f.committed, "file-main|") {
		t.Errorf("commit should be based on the base branch's file, got %q", f.committed)
	}
}

func TestOpenRejectsBadRepository(t *testing.T) {
	req := request()
	req.Repository = "infra"
	if _, err := gitops.NewGitHub().Open(context.Background(), req); err == nil {
		t.Fatal("want an error for a repository without owner")
	}
}
