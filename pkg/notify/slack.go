// Package notify sends NeuroOps messages to humans.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// Notifier sends a short text message.
type Notifier interface {
	Notify(ctx context.Context, text string) error
}

// Slack posts messages to a Slack incoming webhook.
type Slack struct {
	WebhookURL string
	Client     *http.Client
}

// NewSlack returns a Slack notifier, or nil when the webhook URL is empty so
// callers can treat Slack as optional.
func NewSlack(webhookURL string) *Slack {
	if webhookURL == "" {
		return nil
	}
	return &Slack{WebhookURL: webhookURL, Client: &http.Client{Timeout: 5 * time.Second}}
}

// Notify implements Notifier.
func (s *Slack) Notify(ctx context.Context, text string) error {
	body, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.Client.Do(req)
	if err != nil {
		return fmt.Errorf("post to slack: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("slack returned %s", resp.Status)
	}
	return nil
}
