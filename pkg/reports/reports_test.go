package reports

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SamyBaouche/neuroops/pkg/awsauth"
)

func TestPut(t *testing.T) {
	var got Report
	var path, auth string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, auth = r.Method+" "+r.URL.Path, r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(status)
		_, _ = w.Write([]byte("<Code>AccessDenied</Code>"))
	}))
	defer srv.Close()
	s := &S3{Bucket: "b", Region: "us-east-1", Cluster: "demo", Endpoint: srv.URL,
		Credentials: func(context.Context) (awsauth.Credentials, error) {
			return awsauth.Credentials{AccessKeyID: "AKIAX", SecretAccessKey: "s"}, nil
		}}
	at := time.Date(2026, 12, 25, 1, 2, 3, 0, time.UTC)
	report := Report{DecidedAt: at, Namespace: "shop", Workload: "shop/Deployment/api", Remediator: "oomkill",
		Changes: []Change{{Path: "resources.limits.memory", From: "128Mi", To: "192Mi"}}}

	if err := s.Put(context.Background(), report); err != nil {
		t.Fatal(err)
	}
	if want := "PUT /incidents/2026/12/25/010203.000_shop_api_oomkill.json"; path != want {
		t.Errorf("path = %s, want %s", path, want)
	}
	if !strings.Contains(auth, "/us-east-1/s3/aws4_request") || !strings.Contains(auth, "x-amz-content-sha256") {
		t.Errorf("authorization = %s", auth)
	}
	if got.Cluster != "demo" || len(got.Changes) != 1 || got.Changes[0].To != "192Mi" {
		t.Errorf("report = %+v", got)
	}

	status = http.StatusForbidden
	if err := s.Put(context.Background(), report); err == nil || !strings.Contains(err.Error(), "AccessDenied") {
		t.Errorf("want the S3 error, got %v", err)
	}
}

func TestOffWithoutBucket(t *testing.T) {
	if NewS3("", "us-east-1", "demo") != nil {
		t.Error("no bucket must mean no reports")
	}
}
