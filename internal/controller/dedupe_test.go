package controller

import (
	"testing"
	"time"
)

func TestDedupe(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	d := newDedupe(10 * time.Minute)
	d.now = func() time.Time { return now }

	if !d.firstSeen("a") {
		t.Fatal("first sighting should be reported")
	}
	if d.firstSeen("a") {
		t.Fatal("second sighting within the TTL should be suppressed")
	}
	if !d.firstSeen("b") {
		t.Fatal("another key should be reported")
	}
	now = now.Add(11 * time.Minute)
	if !d.firstSeen("a") {
		t.Fatal("a sighting after the TTL should be reported again")
	}
}
