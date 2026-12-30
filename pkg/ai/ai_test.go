package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SamyBaouche/neuroops/pkg/awsauth"
)

type fakeBackend struct {
	text  string
	err   error
	calls int
	user  string
}

func (f *fakeBackend) Complete(_ context.Context, _, user string) (string, Usage, error) {
	f.calls++
	f.user = user
	return f.text, Usage{InputTokens: 1_000_000, OutputTokens: 100_000}, f.err
}

const goodAnswer = "Here is the diagnosis:\n```json\n" +
	`{"category":"bad_probe","root_cause":"The readiness probe calls /nope,\n which returns 404.","confidence":0.95,` +
	`"evidence":["statuscode: 404"],"steps":["Set the path to /ready"],"changes":[` +
	`{"key":"readinessProbe.httpGet.path","to":"/ready"},{"key":"replicaCount","to":"50"},` +
	`{"key":"image.tag","to":"evil"},{"key":"resources.limits.memory","to":"1Gi\nhostNetwork: true"},` +
	`{"key":"readinessProbe.periodSeconds","to":"soon"}]}` + "\n```"

// dummy stands for a password in a log line.
var dummy = strings.Repeat("z7", 5)

func incident() Incident {
	return Incident{
		Namespace: "shop", Workload: "shop/Deployment/api", Container: "api", Reason: "ProgressDeadlineExceeded",
		Logs: "connecting with password=" + dummy,
		Editable: map[string]string{
			"readinessProbe.httpGet.path": "/nope", "readinessProbe.periodSeconds": "5",
			"image.tag": "v2", "resources.limits.memory": "64Mi",
		},
		KnownTags: []string{"v1", "v2"},
	}
}

func TestAdvise(t *testing.T) {
	b := &fakeBackend{text: goodAnswer}
	adv, err := (&Advisor{Backend: b, InputUSD: 0.33, OutputUSD: 2.75}).Advise(context.Background(), incident())
	if err != nil {
		t.Fatal(err)
	}
	if len(adv.Changes) != 1 || adv.Changes[0] != (Change{"readinessProbe.httpGet.path", "/nope", "/ready"}) {
		t.Errorf("changes = %+v, want only the probe path", adv.Changes)
	}
	if len(adv.Dropped) != 4 {
		t.Errorf("dropped = %v, want replicaCount, the unknown tag, the YAML injection and the bad number", adv.Dropped)
	}
	if adv.CostUSD < 0.604 || adv.CostUSD > 0.606 {
		t.Errorf("cost = %v, want 0.33 + 0.275", adv.CostUSD)
	}
	if strings.Contains(b.user, dummy) || strings.Contains(adv.RootCause, "\n") {
		t.Errorf("prompt or answer not cleaned: %q / %q", b.user, adv.RootCause)
	}
}

func TestAdviseRejectsBadAnswers(t *testing.T) {
	for name, text := range map[string]string{
		"not json":       "I think it is DNS.",
		"broken json":    `{"category": "bad_probe", }`,
		"empty cause":    `{"category":"bad_probe","root_cause":" ","confidence":0.9}`,
		"bad category":   `{"category":"gremlins","root_cause":"x","confidence":0.9}`,
		"bad confidence": `{"category":"unknown","root_cause":"x","confidence":95}`,
	} {
		if _, err := (&Advisor{Backend: &fakeBackend{text: text}}).Advise(context.Background(), incident()); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	down := &Advisor{Backend: &fakeBackend{err: errors.New("503")}}
	if _, err := down.Advise(context.Background(), incident()); err == nil {
		t.Error("backend error: want an error")
	}
}

func TestMonthlyBudget(t *testing.T) {
	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	b := &fakeBackend{text: goodAnswer}
	a := &Advisor{Backend: b, InputUSD: 1, MonthlyBudgetUSD: 1, Now: func() time.Time { return now }}
	if _, err := a.Advise(context.Background(), incident()); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Advise(context.Background(), incident()); !errors.Is(err, ErrBudget) || b.calls != 1 {
		t.Errorf("second call: err=%v calls=%d, want ErrBudget and no call", err, b.calls)
	}
	now = now.AddDate(0, 0, 3)
	if _, err := a.Advise(context.Background(), incident()); err != nil {
		t.Errorf("a new month must reset the budget: %v", err)
	}
}

func TestRedact(t *testing.T) {
	// Built at run time so secret scanners do not flag this file.
	word := strings.Repeat("x9", 4)
	gh, aws := "ghp_"+strings.Repeat("a", 36), "AKIA"+strings.Repeat("B", 16)
	for in, leak := range map[string]string{
		"token is " + gh:                                gh,
		"id " + aws + " used":                           aws,
		"postgres://app:" + word + "@db:5432/shop":      word,
		`{"db_password": "` + word + `"}`:               word,
		"API_KEY=" + word + " LOG=info":                 word,
		"Authorization: Bearer " + word:                 word,
		"https://hooks.slack.com/" + "services/T0/B0/x": "T0/B0",
		"mail jane.doe@example.com":                     "jane.doe",
	} {
		if out := Redact(in); strings.Contains(out, leak) {
			t.Errorf("Redact(%q) = %q leaks %q", in, out, leak)
		}
	}
	if s := "listening on :8080, HTTP_TIMEOUT=30s, status 404"; Redact(s) != s {
		t.Errorf("harmless text changed: %q", Redact(s))
	}
	if !SensitiveName("DB_PASSWORD") || SensitiveName("LOG_LEVEL") {
		t.Error("SensitiveName is wrong")
	}
}

func TestBedrockWithPodIdentity(t *testing.T) {
	var credentialCalls int
	mux := http.NewServeMux()
	mux.HandleFunc("/creds", func(w http.ResponseWriter, r *http.Request) {
		credentialCalls++
		if r.Header.Get("Authorization") != "pod-token" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"AccessKeyId": "ASIAX", "SecretAccessKey": "s", "Token": "t",
			"Expiration": time.Now().Add(time.Hour)})
	})
	mux.HandleFunc("/model/", func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Authorization"), "Credential=ASIAX/") ||
			r.URL.Path != "/model/us.amazon.nova-2-lite-v1:0/converse" {
			http.Error(w, `{"message":"bad request"}`, http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"output":{"message":{"content":[{"text":"hi"}]}},` +
			`"usage":{"inputTokens":3,"outputTokens":1}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("pod-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_ACCESS_KEY_ID", "")
	t.Setenv("AWS_CONTAINER_CREDENTIALS_FULL_URI", srv.URL+"/creds")
	t.Setenv("AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE", file)

	b := &Bedrock{Region: "us-east-1", Model: "us.amazon.nova-2-lite-v1:0", MaxTokens: 10, Endpoint: srv.URL,
		Credentials: awsauth.EnvCredentials(nil)}
	for range 2 {
		text, usage, err := b.Complete(context.Background(), "s", "u")
		if err != nil || text != "hi" || usage != (Usage{3, 1}) {
			t.Fatalf("got %q %+v %v", text, usage, err)
		}
	}
	if credentialCalls != 1 {
		t.Errorf("credentials fetched %d times, want 1 (cached)", credentialCalls)
	}
	b.Model = "other"
	_, _, err := b.Complete(context.Background(), "s", "u")
	if err == nil || !strings.Contains(err.Error(), "bad request") {
		t.Errorf("want the provider's message, got %v", err)
	}
}

func TestOllama(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"message":{"content":"hi"},"prompt_eval_count":5,"eval_count":2}`))
	}))
	defer srv.Close()
	text, usage, err := (&Ollama{URL: srv.URL + "/", Model: "m"}).Complete(context.Background(), "s", "u")
	if err != nil || text != "hi" || usage != (Usage{5, 2}) {
		t.Errorf("got %q %+v %v", text, usage, err)
	}
}

// A model that is off, or loading, is not a failure: the incident can wait for it.
func TestOpenAIStarting(t *testing.T) {
	status := http.StatusServiceUnavailable
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
	call := func(url string) error {
		_, _, err := (&OpenAI{URL: url, Model: "m"}).Complete(context.Background(), "s", "u")
		return err
	}
	if err := call(srv.URL); !errors.Is(err, ErrModelStarting) {
		t.Errorf("503: %v", err)
	}
	status = http.StatusNotFound
	if err := call(srv.URL); err == nil || errors.Is(err, ErrModelStarting) {
		t.Errorf("404 is a wrong model name, not a start: %v", err)
	}
	srv.Close()
	if err := call(srv.URL); !errors.Is(err, ErrModelStarting) {
		t.Errorf("connection refused: %v", err)
	}
	if err := call("http://nowhere.invalid"); err == nil || errors.Is(err, ErrModelStarting) {
		t.Errorf("an unknown host is a mistake, not a start: %v", err)
	}
}

func TestOpenAIRequest(t *testing.T) {
	var sent struct {
		ResponseFormat struct {
			Type       string `json:"type"`
			JSONSchema struct {
				Schema struct {
					Required []string `json:"required"`
				} `json:"schema"`
			} `json:"json_schema"`
		} `json:"response_format"`
	}
	path, key := "", ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, key = r.URL.Path, r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&sent)
		_, _ = w.Write([]byte(`{"choices":[]}`))
	}))
	defer srv.Close()
	_, _, err := (&OpenAI{URL: srv.URL + "/", Model: "m", Key: "k"}).Complete(context.Background(), "s", "u")
	if err == nil {
		t.Error("want an error for an answer without choices")
	}
	if path != "/v1/chat/completions" || key != "Bearer k" {
		t.Errorf("path = %q, authorization = %q", path, key)
	}
	if f := sent.ResponseFormat; f.Type != "json_schema" || len(f.JSONSchema.Schema.Required) != 6 {
		t.Errorf("response_format = %+v", f)
	}
}

// Every backend must behave the same: the advisor does not know which one answers.
func TestBackendsBehaveTheSame(t *testing.T) {
	answer, _ := json.Marshal(goodAnswer)
	creds := func(context.Context) (awsauth.Credentials, error) {
		return awsauth.Credentials{AccessKeyID: "AKIAX", SecretAccessKey: "s"}, nil
	}
	backends := map[string]struct {
		reply string
		build func(url string) Backend
	}{
		"bedrock": {
			reply: `{"output":{"message":{"content":[{"text":` + string(answer) +
				`}]}},"usage":{"inputTokens":9,"outputTokens":3}}`,
			build: func(url string) Backend {
				return &Bedrock{Region: "us-east-1", Model: "m", MaxTokens: 10, Endpoint: url, Credentials: creds}
			},
		},
		"ollama": {
			reply: `{"message":{"content":` + string(answer) + `},"prompt_eval_count":9,"eval_count":3}`,
			build: func(url string) Backend { return &Ollama{URL: url, Model: "m", MaxTokens: 10} },
		},
		"openai": {
			reply: `{"choices":[{"message":{"content":` + string(answer) +
				`}}],"usage":{"prompt_tokens":9,"completion_tokens":3}}`,
			build: func(url string) Backend { return &OpenAI{URL: url, Model: "m", MaxTokens: 10} },
		},
	}
	for name, b := range backends {
		t.Run(name, func(t *testing.T) {
			status, reply, sent := http.StatusOK, b.reply, ""
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				sent = string(raw)
				w.WriteHeader(status)
				_, _ = w.Write([]byte(reply))
			}))
			defer srv.Close()
			advisor := &Advisor{Backend: b.build(srv.URL), Timeout: time.Second}

			advice, err := advisor.Advise(context.Background(), incident())
			if err != nil {
				t.Fatal(err)
			}
			if advice.Category != "bad_probe" || advice.Usage != (Usage{9, 3}) || len(advice.Changes) != 1 ||
				advice.Changes[0].To != "/ready" {
				t.Errorf("advice = %+v", advice)
			}
			if strings.Contains(sent, dummy) {
				t.Error("the password reached the model")
			}

			reply = strings.ReplaceAll(b.reply, "bad_probe", "gremlins")
			if _, err := advisor.Advise(context.Background(), incident()); err == nil {
				t.Error("want an error for an unknown category")
			}
			status, reply = http.StatusTooManyRequests, `{"message":"slow down"}`
			if _, err := advisor.Advise(context.Background(), incident()); err == nil ||
				!strings.Contains(err.Error(), "slow down") {
				t.Errorf("want the provider's message, got %v", err)
			}
		})
	}
}

func TestFromEnv(t *testing.T) {
	if a, err := FromEnv(); a != nil || err != nil {
		t.Errorf("AI must be off by default, got %v %v", a, err)
	}
	t.Setenv("NEUROOPS_AI_PROVIDER", "bedrock")
	t.Setenv("NEUROOPS_AI_MODEL", "us.amazon.nova-2-lite-v1:0")
	t.Setenv("NEUROOPS_AI_MONTHLY_USD", "1")
	a, err := FromEnv()
	if err != nil || a.MonthlyBudgetUSD != 1 || a.Timeout != 30*time.Second {
		t.Errorf("got %+v %v", a, err)
	}
	t.Setenv("NEUROOPS_AI_MONTHLY_USD", "lots")
	if _, err := FromEnv(); err == nil {
		t.Error("want an error for a bad number")
	}
	t.Setenv("NEUROOPS_AI_MONTHLY_USD", "")
	t.Setenv("NEUROOPS_AI_PROVIDER", "openai")
	if _, err := FromEnv(); err == nil {
		t.Error("want an error without a URL")
	}
	t.Setenv("NEUROOPS_AI_OPENAI_URL", "http://llm")
	t.Setenv("NEUROOPS_AI_COLD_START_SECONDS", "900")
	if a, err := FromEnv(); err != nil || a.ColdStart != 15*time.Minute {
		t.Errorf("got %+v %v", a, err)
	}
	t.Setenv("NEUROOPS_AI_PROVIDER", "crystal-ball")
	if _, err := FromEnv(); err == nil {
		t.Error("want an error for an unknown provider")
	}
}
