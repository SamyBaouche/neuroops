// Package reports keeps one JSON report per incident in an S3 bucket, so that
// the history survives the cluster.
package reports

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/SamyBaouche/neuroops/pkg/awsauth"
)

// Change is one proposed edit.
type Change struct {
	Path string `json:"path"`
	From string `json:"from"`
	To   string `json:"to"`
}

// Report is everything NeuroOps knew and decided about one incident.
type Report struct {
	Cluster        string            `json:"cluster,omitempty"`
	DetectedAt     time.Time         `json:"detectedAt"`
	DecidedAt      time.Time         `json:"decidedAt"`
	Policy         string            `json:"policy"`
	Mode           string            `json:"mode"`
	Remediator     string            `json:"remediator"`
	Namespace      string            `json:"namespace"`
	Workload       string            `json:"workload"`
	Container      string            `json:"container,omitempty"`
	Reason         string            `json:"reason"`
	Evidence       map[string]string `json:"evidence,omitempty"`
	Result         string            `json:"result"`
	Message        string            `json:"message"`
	Changes        []Change          `json:"changes,omitempty"`
	Advice         string            `json:"advice,omitempty"`
	AIProposed     bool              `json:"aiProposed"`
	PullRequestURL string            `json:"pullRequestURL,omitempty"`
}

// S3 writes reports to a bucket. It needs s3:PutObject and nothing else.
type S3 struct {
	Bucket, Region, Cluster string
	HTTP                    *http.Client
	Credentials             func(ctx context.Context) (awsauth.Credentials, error)
	// Endpoint and Now are replaced by tests.
	Endpoint string
	Now      func() time.Time
}

// NewS3 returns nil when bucket is empty: reports are off.
func NewS3(bucket, region, cluster string) *S3 {
	if bucket == "" {
		return nil
	}
	client := &http.Client{Timeout: 5 * time.Second}
	return &S3{Bucket: bucket, Region: region, Cluster: cluster, HTTP: client,
		Credentials: awsauth.EnvCredentials(client)}
}

// Put stores the report as incidents/<yyyy>/<mm>/<dd>/<time>_<namespace>_<name>_<remediator>.json.
func (s *S3) Put(ctx context.Context, r Report) error {
	r.Cluster = s.Cluster
	body, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	endpoint := s.Endpoint
	if endpoint == "" {
		endpoint = "https://" + s.Bucket + ".s3." + s.Region + ".amazonaws.com"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint+"/"+key(r), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	creds, err := s.Credentials(ctx)
	if err != nil {
		return fmt.Errorf("aws credentials: %w", err)
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	awsauth.Sign(req, body, creds, s.Region, "s3", now())

	client := s.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("s3: %s: %s", resp.Status, msg)
	}
	return nil
}

func key(r Report) string {
	at := r.DecidedAt.UTC()
	name := strings.Join([]string{at.Format("150405.000"), r.Namespace, r.Workload[strings.LastIndex(r.Workload, "/")+1:],
		r.Remediator}, "_")
	// Kubernetes names already fit; this keeps the signature valid whatever comes in.
	safe := strings.Map(func(c rune) rune {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || strings.ContainsRune("-_.", c) {
			return c
		}
		return '-'
	}, strings.ToLower(name))
	return "incidents/" + at.Format("2006/01/02") + "/" + safe + ".json"
}
