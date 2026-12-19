package notify

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

var ntfyClient = &http.Client{Timeout: 10 * time.Second}

// ntfyChannel publishes notifications to an ntfy topic.
type ntfyChannel struct {
	topicURL string
}

// newNtfyChannel returns a channel to a topic on an ntfy server, such as
// "https://ntfy.sh".
func newNtfyChannel(server, topic string) *ntfyChannel {
	return &ntfyChannel{topicURL: strings.TrimSuffix(server, "/") + "/" + topic}
}

func (*ntfyChannel) Name() string { return "ntfy" }

func (s *ntfyChannel) Send(ctx context.Context, title, message string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.topicURL, strings.NewReader(message))
	if err != nil {
		return err
	}
	req.Header.Set("Title", title)
	resp, err := ntfyClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("ntfy: %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	return nil
}
