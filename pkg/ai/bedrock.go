package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/SamyBaouche/neuroops/pkg/awsauth"
)

// Bedrock calls the Amazon Bedrock Converse API, signed by pkg/awsauth.
type Bedrock struct {
	Region    string
	Model     string // model or inference profile ID
	MaxTokens int
	HTTP      *http.Client
	// Credentials returns the AWS credentials to sign with.
	Credentials func(ctx context.Context) (awsauth.Credentials, error)
	// Endpoint and Now are replaced by tests.
	Endpoint string
	Now      func() time.Time
}

var _ Backend = (*Bedrock)(nil)

// Complete implements Backend.
func (b *Bedrock) Complete(ctx context.Context, system, user string) (string, Usage, error) {
	type block struct {
		Text string `json:"text"`
	}
	body, err := json.Marshal(map[string]any{
		"system":          []block{{system}},
		"messages":        []map[string]any{{keyRole: "user", keyContent: []block{{user}}}},
		"inferenceConfig": map[string]any{"maxTokens": b.MaxTokens, "temperature": 0},
	})
	if err != nil {
		return "", Usage{}, err
	}
	endpoint := b.Endpoint
	if endpoint == "" {
		endpoint = "https://bedrock-runtime." + b.Region + ".amazonaws.com"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		endpoint+"/model/"+awsauth.EscapeSegment(b.Model)+"/converse", bytes.NewReader(body))
	if err != nil {
		return "", Usage{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	creds, err := b.Credentials(ctx)
	if err != nil {
		return "", Usage{}, fmt.Errorf("aws credentials: %w", err)
	}
	now := time.Now
	if b.Now != nil {
		now = b.Now
	}
	awsauth.Sign(req, body, creds, b.Region, "bedrock", now())

	var out struct {
		Output struct {
			Message struct {
				Content []block `json:"content"`
			} `json:"message"`
		} `json:"output"`
		Usage struct {
			InputTokens  int `json:"inputTokens"`
			OutputTokens int `json:"outputTokens"`
		} `json:"usage"`
	}
	if err := doJSON(b.HTTP, req, &out); err != nil {
		return "", Usage{}, err
	}
	var text strings.Builder
	for _, c := range out.Output.Message.Content {
		text.WriteString(c.Text)
	}
	return text.String(), Usage{InputTokens: out.Usage.InputTokens, OutputTokens: out.Usage.OutputTokens}, nil
}
