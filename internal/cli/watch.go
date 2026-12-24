package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"
)

const clearScreen = "\033[H\033[2J"

// Watch redraws incidents and policies every interval until ctx is done.
func Watch(ctx context.Context, w io.Writer, c client.Reader, namespace string, interval time.Duration) error {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		frame, err := Frame(ctx, c, namespace, time.Now())
		if err != nil {
			return err
		}
		if _, err := io.WriteString(w, clearScreen+frame); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Frame renders one screen of the live view.
func Frame(ctx context.Context, c client.Reader, namespace string, now time.Time) (string, error) {
	incidents, err := LoadIncidents(ctx, c, namespace)
	if err != nil {
		return "", err
	}
	policies, err := LoadPolicies(ctx, c)
	if err != nil {
		return "", err
	}
	scope := namespace
	if scope == "" {
		scope = "all namespaces"
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "NeuroOps  %s  %s  (Ctrl-C to quit)\n\n", scope, now.Format("15:04:05"))
	fmt.Fprintf(&b, "Incidents (%d)\n", len(incidents))
	if err := WriteIncidents(&b, incidents, FormatTable, now); err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "\nPolicies (%d)\n", len(policies))
	if err := WritePolicies(&b, policies, FormatTable, now); err != nil {
		return "", err
	}
	return b.String(), nil
}
