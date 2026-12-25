// Package awsauth finds AWS credentials and signs requests (SigV4). NeuroOps
// makes two kinds of AWS calls (Bedrock and S3), which does not justify the AWS
// SDK and its twenty or so modules in the operator image.
package awsauth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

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
		if err := getJSON(httpClient, req, &out); err != nil {
			return Credentials{}, fmt.Errorf("pod identity agent: %w", err)
		}
		cached = Credentials{AccessKeyID: out.AccessKeyID, SecretAccessKey: out.SecretAccessKey,
			SessionToken: out.Token, Expiration: out.Expiration}
		return cached, nil
	}
}

// Sign adds an AWS Signature Version 4 to a request without query string. For S3,
// use keys made of A-Z a-z 0-9 - _ . ~ only: S3 escapes paths once, not twice.
func Sign(req *http.Request, body []byte, c Credentials, region, service string, now time.Time) {
	stamp := now.UTC().Format("20060102T150405Z")
	day := stamp[:8]
	req.Header.Set("X-Amz-Date", stamp)

	headers := [][2]string{}
	if ct := req.Header.Get("Content-Type"); ct != "" {
		headers = append(headers, [2]string{"content-type", ct})
	}
	headers = append(headers, [2]string{"host", req.URL.Host})
	if service == "s3" {
		// S3 wants the hash of the body as a signed header too.
		req.Header.Set("X-Amz-Content-Sha256", hexSHA256(body))
		headers = append(headers, [2]string{"x-amz-content-sha256", hexSHA256(body)})
	}
	headers = append(headers, [2]string{"x-amz-date", stamp})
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
		segments[i] = EscapeSegment(segments[i])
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

// EscapeSegment escapes everything but A-Z a-z 0-9 - _ . ~, as SigV4 requires.
func EscapeSegment(s string) string {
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

// getJSON sends a request and decodes a 200 answer.
func getJSON(c *http.Client, req *http.Request, out any) error {
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	return json.Unmarshal(body, out)
}
