package notify_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SamyBaouche/neuroops/pkg/notify"
)

func TestNewSlackIsOptional(t *testing.T) {
	if notify.NewSlack("") != nil {
		t.Fatal("NewSlack(\"\") should return nil")
	}
}

func TestSlackPostsText(t *testing.T) {
	var got map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode: %v", err)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	if err := notify.NewSlack(srv.URL).Notify(context.Background(), "hello"); err != nil {
		t.Fatal(err)
	}
	if got["text"] != "hello" {
		t.Fatalf("text = %q, want hello", got["text"])
	}
}

func TestSlackReportsErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	if err := notify.NewSlack(srv.URL).Notify(context.Background(), "x"); err == nil {
		t.Fatal("want an error on 403")
	}
}
