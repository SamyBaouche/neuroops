package awsauth

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// The expected signature comes from botocore, the AWS reference in Python.
func TestSignMatchesBotocore(t *testing.T) {
	body := []byte(`{"a":1}`)
	req, _ := http.NewRequest(http.MethodPost, "https://bedrock-runtime.us-east-1.amazonaws.com/model/"+
		EscapeSegment("us.amazon.nova-2-lite-v1:0")+"/converse", nil)
	req.Header.Set("Content-Type", "application/json")
	Sign(req, body, Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "secret", SessionToken: "session"},
		"us-east-1", "bedrock", time.Date(2026, 12, 24, 19, 8, 40, 0, time.UTC))
	const want = "Signature=73c65f23cf65fc915a0e23ea679df2b1e53182ebf1eb8be28715a8bab25b4a14"
	if got := req.Header.Get("Authorization"); !strings.HasSuffix(got, want) {
		t.Errorf("got  %s\nwant ...%s", got, want)
	}
}

func TestSignS3MatchesBotocore(t *testing.T) {
	req, _ := http.NewRequest(http.MethodPut,
		"https://neuroops-reports-1.s3.us-east-1.amazonaws.com/incidents/2026/12/25/a_b.json", nil)
	req.Header.Set("Content-Type", "application/json")
	Sign(req, []byte(`{"a":1}`),
		Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "secret", SessionToken: "session"},
		"us-east-1", "s3", time.Date(2026, 12, 25, 1, 2, 3, 0, time.UTC))
	const want = "Signature=4cc68d11810aa5a0cc05f154d4723807159c97cc790ca647af645a855e03cf22"
	if got := req.Header.Get("Authorization"); !strings.HasSuffix(got, want) {
		t.Errorf("got  %s\nwant ...%s", got, want)
	}
}
