package notify

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"tracer/libs/types"
)

// NotificationType represents the type/severity of notification.
type NotificationType string

const (
	TypeAlert        NotificationType = "alert"        // Error alerts requiring attention
	TypeLifecycle    NotificationType = "lifecycle"    // App lifecycle notifications (start/restart/exit)
	TypeResource     NotificationType = "resource"     // Resource threshold overflow alerts
	TypeWelcome      NotificationType = "welcome"      // Welcome message for new notifiers
	TypeSubscription NotificationType = "subscription" // Subscription confirmation
	TypeUptime       NotificationType = "uptime"       // Uptime status changes (up/down)
)

// LogEntry carries the structured log data behind a log-derived notification
// (TypeAlert). Notifiers render their own presentation from these fields.
type LogEntry struct {
	Level     types.LogLevel
	Message   string
	Context   map[string]string
	GroupID   int64
	LogID     int64
	CreatedAt time.Time
	LogURL    string // panel link to the log entry
}

// ResourceEntry carries the structured data behind a resource-threshold
// notification (TypeResource). Notifiers render their own presentation
// from these fields.
type ResourceEntry struct {
	CPUUsagePercent float64
	MemUsedPercent  float64
	MemTotalMB      int64
	MemUsedMB       int64
	MemAvailableMB  int64
	DiskUsedPercent float64
	DiskTotalGB     int64
	DiskUsedGB      int64
	DiskAvailGB     int64
	Breached        []string // resource names past their threshold ("cpu", "mem", "disk")
	Timestamp       int64
}

// UptimeEntry carries the structured data behind an uptime status change
// notification (TypeUptime). Notifiers render their own presentation
// from these fields.
type UptimeEntry struct {
	Status    types.HealthStatus
	Previous  types.HealthStatus
	Timestamp int64
}

// Notification represents a notification to be sent. Payload's concrete type
// is tied to Type: LogEntry for TypeAlert, ResourceEntry for TypeResource,
// string for the remaining types.
type Notification struct {
	Type          NotificationType
	CollectorName string
	AppName       string
	Payload       any
}

// FormatMessage renders the conventional plain-text presentation used by
// chat-style notifiers (ntfy, telegram): a header naming the app and collector
// (collector only when the notification has no app), and either the log
// message in a code fence with its panel link (LogEntry payload) or the plain
// payload string.
func FormatMessage(n Notification) string {
	prefix := ""
	if n.AppName != "" || n.CollectorName != "" {
		header := n.AppName
		if n.AppName == "" {
			header = n.CollectorName
		} else if n.CollectorName != "" {
			header = fmt.Sprintf("%s@%s", n.AppName, n.CollectorName)
		}
		prefix = header + "\n\n"
	}

	switch p := n.Payload.(type) {
	case LogEntry:
		return formatLogEntry(prefix, p)
	case ResourceEntry:
		return prefix + formatResourceEntry(p)
	case UptimeEntry:
		if p.Previous == "" {
			return prefix + fmt.Sprintf("status: %s", p.Status)
		}
		return prefix + fmt.Sprintf("status changed: %s -> %s", p.Previous, p.Status)
	case string:
		return prefix + p
	default:
		return ""
	}
}

func formatLogEntry(prefix string, p LogEntry) string {
	contextPart := ""
	if context := FormatLogContext(p.Context); context != "" {
		contextPart = "\n\n" + context
	}
	linkPart := ""
	if p.LogURL != "" {
		linkPart = fmt.Sprintf("\n\n[view log](%s)", p.LogURL)
	}

	const fenceOverhead = 8 // "```\n" + "\n```"
	budget := maxAlertMessageBytes - len(prefix) - len(contextPart) - len(linkPart) - fenceOverhead
	message := p.Message
	if budget < len(message) {
		switch {
		case budget <= 0:
			message = ""
		case budget <= 3:
			message = truncateUTF8(message, budget)
		default:
			message = truncateUTF8(message, budget-3) + "..."
		}
	}
	return prefix + "```\n" + message + "\n```" + contextPart + linkPart
}

// Notifier is the interface that all notification providers must implement.
type Notifier interface {
	// Type returns the notifier type (e.g., "telegram", "slack", "email")
	Type() string
	// Name returns the user-defined name for this notifier instance
	Name() string
	// Notify sends a notification
	Notify(n Notification) error
}

// FromRawJSON is a function that creates a Notifier from name and config string.
// The config string is typically JSON specific to the notifier type.
type FromRawJSON func(name, config string) (Notifier, error)

const (
	maxAlertMessageBytes = 3200
	maxContextEntries    = 16
	maxContextKeyBytes   = 64
	maxContextValueBytes = 300
	maxContextBytes      = 1500
)

// FormatLogContext renders log entry context as a bounds-capped markdown code
// block with sorted keys, or an empty string when there is no context.
func FormatLogContext(entries map[string]string) string {
	if len(entries) == 0 {
		return ""
	}
	keys := make([]string, 0, len(entries))
	for key := range entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	var lines []string
	used := 0
	for _, key := range keys {
		if len(lines) == maxContextEntries {
			break
		}
		name := truncateUTF8(sanitizeContextText(key), maxContextKeyBytes)
		value := truncateUTF8(sanitizeContextText(entries[key]), maxContextValueBytes)
		line := name + ": " + value
		sep := 0
		if len(lines) > 0 {
			sep = 1
		}
		if used+sep+len(line) > maxContextBytes {
			remaining := maxContextBytes - used - sep
			if remaining <= 3 {
				break
			}
			line = truncateUTF8(line, remaining-3) + "..."
		}
		lines = append(lines, line)
		used += sep + len(line)
		if used >= maxContextBytes {
			break
		}
	}
	if len(lines) == 0 {
		return ""
	}
	if len(lines) < len(keys) {
		suffix := fmt.Sprintf("... (%d more)", len(keys)-len(lines))
		if used+1+len(suffix) <= maxContextBytes {
			lines = append(lines, suffix)
		}
	}
	return "```\n" + strings.Join(lines, "\n") + "\n```"
}

func sanitizeContextText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "`", "'")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			b.WriteByte('?')
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

func truncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if max <= 0 {
		return ""
	}
	i := max
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i]
}

func formatResourceEntry(p ResourceEntry) string {
	return fmt.Sprintf(
		"resource threshold breached: %s\n\nCPU: %.1f%%\nMemory: %d / %d MB (%.1f%%)\nDisk: %d / %d GB (%.1f%%)",
		strings.Join(p.Breached, ", "),
		p.CPUUsagePercent,
		p.MemUsedMB, p.MemTotalMB, p.MemUsedPercent,
		p.DiskUsedGB, p.DiskTotalGB, p.DiskUsedPercent,
	)
}
