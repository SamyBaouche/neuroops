package ai

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// Bedrock calls the Amazon Bedrock Converse API. The request is signed here
// (SigV4) rather than with the AWS SDK: one call does not justify some twenty
// more modules in the operator image.
type Bedrock struct {
	Region    string
	Model     string // model or inference profile ID
	MaxTokens int
	HTTP      *http.Client
	// Credentials returns the AWS credentials to sign with.
	Credentials func(ctx context.Context) (Credentials, error)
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
		endpoint+"/model/"+escapeSegment(b.Model)+"/converse", bytes.NewReader(body))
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
	sign(req, body, creds, b.Region, "bedrock", now())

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

// Credentials are AWS credentials. Expiration is zero for static ones.
type Credentials struct {
	AccessKeyID, SecretAccessKey, SessionToken string
	Expiration                                 time.Time
}

// EnvCredentials returns a source for the two cases NeuroOps runs in: EKS Pod
// Identity (AWS_CONTAINER_CREDENTIALS_FULL_URI and a token file, both injected
// by EKS) and, for local runs, the AWS_ACCESS_KEY_ID variables.
func EnvCredentials(httpClient *http.Client) func(context.Context) (Credentials, error) {
	var mu sync.Mutex
	var cached Credentials
	return func(ctx context.Context) (Credentials, error) {
		if id := os.Getenv("AWS_ACCESS_KEY_ID"); id != "" {
			return Credentials{AccessKeyID: id, SecretAccessKey: os.Getenv("AWS_SECRET_ACCESS_KEY"),
				SessionToken: os.Getenv("AWS_SESSION_TOKEN")}, nil
		}
		mu.Lock()
		defer mu.Unlock()
		if time.Until(cached.Expiration) > 5*time.Minute {
			return cached, nil
		}
		uri := os.Getenv("AWS_CONTAINER_CREDENTIALS_FULL_URI")
		if uri == "" {
			return Credentials{}, errors.New("no EKS Pod Identity association and no AWS_ACCESS_KEY_ID")
		}
		token, err := os.ReadFile(os.Getenv("AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE"))
		if err != nil {
			return Credentials{}, fmt.Errorf("pod identity token: %w", err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
		if err != nil {
			return Credentials{}, err
		}
		req.Header.Set("Authorization", strings.TrimSpace(string(token)))
		var out struct {
			AccessKeyID     string    `json:"AccessKeyId"`
			SecretAccessKey string    `json:"SecretAccessKey"`
			Token           string    `json:"Token"`
			Expiration      time.Time `json:"Expiration"`
		}
		if err := doJSON(httpClient, req, &out); err != nil {
			return Credentials{}, fmt.Errorf("pod identity agent: %w", err)
		}
		cached = Credentials{AccessKeyID: out.AccessKeyID, SecretAccessKey: out.SecretAccessKey,
			SessionToken: out.Token, Expiration: out.Expiration}
		return cached, nil
	}
}

// sign adds an AWS Signature Version 4 to a request without query string.
func sign(req *http.Request, body []byte, c Credentials, region, service string, now time.Time) {
	stamp := now.UTC().Format("20060102T150405Z")
	day := stamp[:8]
	req.Header.Set("X-Amz-Date", stamp)

	headers := [][2]string{}
	if ct := req.Header.Get("Content-Type"); ct != "" {
		headers = append(headers, [2]string{"content-type", ct})
	}
	headers = append(headers, [2]string{"host", req.URL.Host}, [2]string{"x-amz-date", stamp})
	if c.SessionToken != "" {
		req.Header.Set("X-Amz-Security-Token", c.SessionToken)
		headers = append(headers, [2]string{"x-amz-security-token", c.SessionToken})
	}
	var canonical strings.Builder
	names := make([]string, 0, len(headers))
	for _, h := range headers {
		canonical.WriteString(h[0] + ":" + h[1] + "\n")
		names = append(names, h[0])
	}
	signed := strings.Join(names, ";")

	// Every path segment is escaped once more than on the wire (except for S3).
	segments := strings.Split(req.URL.EscapedPath(), "/")
	for i := range segments {
		segments[i] = escapeSegment(segments[i])
	}
	path := strings.Join(segments, "/")
	if path == "" {
		path = "/"
	}
	request := strings.Join([]string{req.Method, path, "", canonical.String(), signed, hexSHA256(body)}, "\n")
	scope := strings.Join([]string{day, region, service, "aws4_request"}, "/")
	toSign := strings.Join([]string{"AWS4-HMAC-SHA256", stamp, scope, hexSHA256([]byte(request))}, "\n")

	key := []byte("AWS4" + c.SecretAccessKey)
	for _, part := range []string{day, region, service, "aws4_request"} {
		key = hmacSHA256(key, part)
	}
	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		c.AccessKeyID, scope, signed, hex.EncodeToString(hmacSHA256(key, toSign))))
}

// escapeSegment escapes everything but A-Z a-z 0-9 - _ . ~, as SigV4 requires.
func escapeSegment(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

func hexSHA256(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, s string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(s))
	return m.Sum(nil)
}
