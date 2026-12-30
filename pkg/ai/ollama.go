package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// Message fields, the same in every API.
const (
	keyRole    = "role"
	keyContent = "content"
)

// Ollama runs a model inside your own network: nothing leaves it.
type Ollama struct {
	URL       string // e.g. http://ollama.ollama.svc:11434
	Model     string
	MaxTokens int
	HTTP      *http.Client
}

var _ Backend = (*Ollama)(nil)

// Complete implements Backend with Ollama's chat API.
func (o *Ollama) Complete(ctx context.Context, system, user string) (string, Usage, error) {
	in := map[string]any{
		"model": o.Model, "stream": false, "format": answerSchema,
		"messages": []map[string]string{{keyRole: "system", keyContent: system}, {keyRole: "user", keyContent: user}},
		// Ollama cuts long prompts to a small default context without an error.
		"options": map[string]any{"temperature": 0, "num_predict": o.MaxTokens, "num_ctx": 16384},
	}
	var out struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		PromptEvalCount int `json:"prompt_eval_count"`
		EvalCount       int `json:"eval_count"`
	}
	body, err := json.Marshal(in)
	if err != nil {
		return "", Usage{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(o.URL, "/")+"/api/chat",
		bytes.NewReader(body))
	if err != nil {
		return "", Usage{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if err := doJSON(o.HTTP, req, &out); err != nil {
		return "", Usage{}, err
	}
	return out.Message.Content, Usage{InputTokens: out.PromptEvalCount, OutputTokens: out.EvalCount}, nil
}

// statusError is an answer other than 200.
type statusError struct {
	code int
	text string
}

func (e *statusError) Error() string { return e.text }

// doJSON sends a request and decodes a 200 answer. Errors carry the start of
// the body, which holds the provider's message.
func doJSON(c *http.Client, req *http.Request, out any) error {
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return &statusError{code: resp.StatusCode, text: resp.Status + ": " + tail(string(body), 300)}
	}
	return json.Unmarshal(body, out)
}
