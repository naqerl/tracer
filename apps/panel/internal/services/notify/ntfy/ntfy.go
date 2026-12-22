package ntfy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"tracer/apps/panel/internal/services/notify"
	"tracer/libs/types"
)

// Config represents ntfy notifier configuration.
type Config struct {
	URL   string `json:"url"`
	Topic string `json:"topic"`
}

// Notifier sends notifications via ntfy.
type Notifier struct {
	name   string
	url    string
	topic  string
	client *http.Client
}

// New creates a new ntfy notifier.
func New(name, url, topic string) (*Notifier, error) {
	url = strings.TrimRight(strings.TrimSpace(url), "/")
	topic = strings.TrimSpace(topic)
	if url == "" || topic == "" {
		return nil, fmt.Errorf("url and topic are required")
	}

	return &Notifier{
		name:  name,
		url:   url,
		topic: topic,
		client: &http.Client{
			Timeout: 10 * time.Second,
		},
	}, nil
}

// Type returns the notifier type.
func (n *Notifier) Type() string {
	return "ntfy"
}

// Name returns the user-defined name for this notifier instance.
func (n *Notifier) Name() string {
	return n.name
}

// Notify sends a notification rendered from the structured data.
func (n *Notifier) Notify(notification notify.Notification) error {
	req, err := http.NewRequest(http.MethodPost, n.url+"/"+n.topic, bytes.NewBufferString(notify.FormatMessage(notification)))
	if err != nil {
		return fmt.Errorf("build ntfy request: %w", err)
	}

	headers := buildHeaders(notification)
	req.Header.Set("Content-Type", "text/markdown; charset=utf-8")
	req.Header.Set("Markdown", "yes")
	req.Header.Set("Title", headers.Title)
	req.Header.Set("Tags", headers.Tags)
	req.Header.Set("Priority", headers.Priority)
	if headers.Click != "" {
		req.Header.Set("Click", headers.Click)
	}

	resp, err := n.client.Do(req)
	if err != nil {
		return fmt.Errorf("send ntfy notification: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("ntfy returned %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}

	return nil
}

// FromRawJSON creates an ntfy notifier from config string (JSON).
func FromRawJSON(name, config string) (notify.Notifier, error) {
	var cfg Config
	if err := json.Unmarshal([]byte(config), &cfg); err != nil {
		return nil, fmt.Errorf("parse ntfy config: %w", err)
	}

	return New(name, cfg.URL, cfg.Topic)
}

const maxTitleLength = 72

// notificationHeaders holds the ntfy HTTP headers derived from a notification.
type notificationHeaders struct {
	Title    string
	Tags     string
	Priority string
	Click    string
}

func buildHeaders(n notify.Notification) notificationHeaders {
	h := notificationHeaders{
		Title:    "Tracer notification",
		Tags:     string(n.Type),
		Priority: "3",
	}

	switch n.Type {
	case notify.TypeAlert:
		h.Title = truncateTitle(notificationTarget(n) + ": " + alertReason(n.Payload))
		h.Tags = "warning"
		h.Priority = "4"
		if p, ok := n.Payload.(notify.LogEntry); ok {
			h.Click = safeURL(p.LogURL)
		}
	case notify.TypeResource:
		h.Title = truncateTitle(resourceTitle(n))
		h.Tags = "warning"
	case notify.TypeUptime:
		switch status := uptimeStatus(n); status {
		case string(types.HealthStatusDown):
			h.Title = truncateTitle(notificationTarget(n) + " down")
			h.Tags = "rotating_light"
			h.Priority = "4"
		case string(types.HealthStatusUp):
			h.Title = truncateTitle(notificationTarget(n) + " recovered")
			h.Tags = "white_check_mark"
		default:
			h.Title = truncateTitle(uptimeTitle(n, status))
			h.Tags = "information_source"
		}
	case notify.TypeLifecycle:
		h.Title = truncateTitle(lifecycleTitle(n))
		h.Tags = "information_source"
	case notify.TypeWelcome:
		h.Title = "Tracer welcome"
		h.Tags = "wave"
	case notify.TypeSubscription:
		h.Title = "Tracer subscription"
		h.Tags = "white_check_mark"
	default:
		if n.AppName != "" || n.CollectorName != "" {
			h.Title = truncateTitle(notificationTarget(n) + ": " + sanitizeTitle(string(n.Type)))
		}
	}

	return h
}

func notificationTarget(n notify.Notification) string {
	switch {
	case n.AppName != "" && n.CollectorName != "":
		return n.AppName + "@" + n.CollectorName
	case n.AppName != "":
		return n.AppName
	case n.CollectorName != "":
		return n.CollectorName
	default:
		return "tracer"
	}
}

func alertReason(payload any) string {
	switch p := payload.(type) {
	case notify.LogEntry:
		line := strings.TrimSpace(strings.SplitN(p.Message, "\n", 2)[0])
		if line != "" {
			return sanitizeTitle(line)
		}
		return "error"
	case string:
		if reason := sanitizeTitle(p); reason != "" {
			return reason
		}
		return "error"
	default:
		return "error"
	}
}

func resourceTitle(n notify.Notification) string {
	breached := "resource"
	if p, ok := n.Payload.(notify.ResourceEntry); ok {
		if len(p.Breached) > 0 {
			breached = strings.Join(p.Breached, ", ")
		}
	}
	return notificationTarget(n) + " - " + breached + " above threshold"
}

func uptimeStatus(n notify.Notification) string {
	switch p := n.Payload.(type) {
	case notify.UptimeEntry:
		return string(p.Status)
	default:
		return ""
	}
}

func uptimeTitle(n notify.Notification, status string) string {
	if status == "" {
		return notificationTarget(n) + " status changed"
	}
	return notificationTarget(n) + " " + sanitizeTitle(status)
}

func lifecycleTitle(n notify.Notification) string {
	kind := ""
	if p, ok := n.Payload.(string); ok {
		kind = sanitizeTitle(p)
	}
	if kind == "" {
		return notificationTarget(n) + " lifecycle"
	}
	return notificationTarget(n) + " lifecycle: " + kind
}

func sanitizeTitle(s string) string {
	fields := strings.Fields(s)
	var b strings.Builder
	for i, field := range fields {
		if i > 0 {
			b.WriteByte(' ')
		}
		for _, r := range field {
			if r >= 0x20 && r <= 0x7e {
				b.WriteRune(r)
			} else {
				b.WriteByte('?')
			}
		}
	}
	return strings.TrimSpace(b.String())
}

func truncateTitle(s string) string {
	s = sanitizeTitle(s)
	if len(s) <= maxTitleLength {
		return s
	}
	return strings.TrimSpace(s[:maxTitleLength-3]) + "..."
}

func safeURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	for _, r := range raw {
		if r < 0x21 || r > 0x7e {
			return ""
		}
	}
	return raw
}
