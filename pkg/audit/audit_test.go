package audit

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestLogWritesOneJSONLinePerRecord(t *testing.T) {
	var buf bytes.Buffer
	l := New(&buf)
	l.now = func() time.Time { return time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC) }

	if err := l.Log(Record{Policy: "default", Result: "refused", Message: "rate limited"}); err != nil {
		t.Fatal(err)
	}
	if err := l.Log(Record{Policy: "default", Result: "pr-opened",
		Changes: []Change{{Path: "resources.limits.memory", From: "128Mi", To: "192Mi"}}}); err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2:\n%s", len(lines), buf.String())
	}
	var first Record
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatal(err)
	}
	if first.Kind != Kind || first.Result != "refused" || first.Time.IsZero() {
		t.Errorf("first record = %+v", first)
	}
	if !strings.Contains(lines[1], `"to":"192Mi"`) {
		t.Errorf("second line misses the change: %s", lines[1])
	}
}

func TestNilLoggerDiscards(t *testing.T) {
	var l *Logger
	if err := l.Log(Record{}); err != nil {
		t.Fatal(err)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestLogReportsWriteErrors(t *testing.T) {
	if err := New(failingWriter{}).Log(Record{}); err == nil {
		t.Fatal("want an error")
	}
}
