package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
)

// ErrModelStarting means that nothing answers at the model's address, or that
// the server says it is not ready. A self-hosted model that scales to zero is in
// this state until its GPU node is up.
var ErrModelStarting = errors.New("the model is not running yet")

// OpenAI talks to any server with the OpenAI chat API, such as vLLM.
type OpenAI struct {
	URL       string // e.g. http://llm.llm.svc:8000
	Model     string
	Key       string // optional
	MaxTokens int
	HTTP      *http.Client
}

var _ Backend = (*OpenAI)(nil)

// Complete implements Backend. The server is asked to follow the JSON schema of
// the answer while it generates it.
func (o *OpenAI) Complete(ctx context.Context, system, user string) (string, Usage, error) {
	body, err := json.Marshal(map[string]any{
		"model": o.Model, "temperature": 0, "max_tokens": o.MaxTokens,
		"messages": []map[string]string{{keyRole: "system", keyContent: system}, {keyRole: "user", keyContent: user}},
		"response_format": map[string]any{
			"type":        "json_schema",
			"json_schema": map[string]any{"name": "diagnosis", "strict": true, "schema": answerSchema},
		},
	})
	if err != nil {
		return "", Usage{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(o.URL, "/")+"/v1/chat/completions",
		bytes.NewReader(body))
	if err != nil {
		return "", Usage{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if o.Key != "" {
		req.Header.Set("Authorization", "Bearer "+o.Key)
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := doJSON(o.HTTP, req, &out); err != nil {
		if notRunning(err) {
			err = fmt.Errorf("%w: %w", ErrModelStarting, err)
		}
		return "", Usage{}, err
	}
	usage := Usage{InputTokens: out.Usage.PromptTokens, OutputTokens: out.Usage.CompletionTokens}
	if len(out.Choices) == 0 {
		return "", usage, errors.New("the answer has no choices")
	}
	return out.Choices[0].Message.Content, usage, nil
}

// notRunning tells a server that is off or loading from a wrong configuration:
// an unknown host name is a mistake, waiting would not help.
func notRunning(err error) bool {
	var status *statusError
	if errors.As(err, &status) {
		return status.code == http.StatusServiceUnavailable
	}
	var dns *net.DNSError
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial" && !errors.As(err, &dns)
}
