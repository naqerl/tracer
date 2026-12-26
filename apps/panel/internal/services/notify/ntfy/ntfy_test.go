package ntfy

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"tracer/apps/panel/internal/services/notify"
	"tracer/libs/types"
)

func TestBuildHeadersAlert(t *testing.T) {
	logURL := "https://tracer.naqerl.com/panel/collectors/cyberpass/apps/backend-production/logs/2715984"
	n := notify.Notification{
		Type:          notify.TypeAlert,
		CollectorName: "cyberpass",
		AppName:       "backend-production",
		Payload: notify.LogEntry{
			Message: "All retry attempts failed: Telegram\nsecond line",
			LogURL:  logURL,
		},
	}

	got := buildHeaders(n)
	if got.Title != "backend-production@cyberpass: All retry attempts failed: Telegram" {
		t.Errorf("Title = %q", got.Title)
	}
	if got.Tags != "warning" {
		t.Errorf("Tags = %q, want warning", got.Tags)
	}
	if got.Priority != "4" {
		t.Errorf("Priority = %q, want 4", got.Priority)
	}
	if got.Click != logURL {
		t.Errorf("Click = %q, want %q", got.Click, logURL)
	}
}

func TestBuildHeadersAlertWithoutURL(t *testing.T) {
	n := notify.Notification{
		Type:          notify.TypeAlert,
		CollectorName: "prod",
		AppName:       "api",
		Payload:       notify.LogEntry{Message: "boom"},
	}

	got := buildHeaders(n)
	if got.Click != "" {
		t.Errorf("Click = %q, want empty", got.Click)
	}
}

func TestBuildHeadersAlertTitleASCIIAndBounded(t *testing.T) {
	long := "Ошибка подключения к базе данных: " + strings.Repeat("x", 200)
	n := notify.Notification{
		Type:          notify.TypeAlert,
		CollectorName: "prod",
		AppName:       "api",
		Payload:       notify.LogEntry{Message: long},
	}

	got := buildHeaders(n)
	if len(got.Title) > maxTitleLength {
		t.Errorf("Title length = %d, want <= %d: %q", len(got.Title), maxTitleLength, got.Title)
	}
	if !strings.HasSuffix(got.Title, "...") {
		t.Errorf("Title = %q, want truncation suffix", got.Title)
	}
	for _, r := range got.Title {
		if r < 0x20 || r > 0x7e {
			t.Errorf("Title contains non-ASCII or control rune %q in %q", r, got.Title)
		}
	}
}

func TestBuildHeadersResource(t *testing.T) {
	n := notify.Notification{
		Type:          notify.TypeResource,
		CollectorName: "cyberpass",
		Payload: notify.ResourceEntry{
			Breached: []string{"cpu", "disk"},
		},
	}

	got := buildHeaders(n)
	if got.Title != "cyberpass - cpu, disk above threshold" {
		t.Errorf("Title = %q", got.Title)
	}
	if got.Tags != "warning" {
		t.Errorf("Tags = %q, want warning", got.Tags)
	}
	if got.Priority != "3" {
		t.Errorf("Priority = %q, want 3", got.Priority)
	}
	if got.Click != "" {
		t.Errorf("Click = %q, want empty", got.Click)
	}
}

func TestBuildHeadersUptime(t *testing.T) {
	tests := []struct {
		name     string
		status   types.HealthStatus
		previous types.HealthStatus
		title    string
		tags     string
		priority string
	}{
		{
			name:     "down",
			status:   types.HealthStatusDown,
			previous: types.HealthStatusUp,
			title:    "naqerl.com@lab down",
			tags:     "rotating_light",
			priority: "4",
		},
		{
			name:     "up",
			status:   types.HealthStatusUp,
			previous: types.HealthStatusDown,
			title:    "naqerl.com@lab recovered",
			tags:     "white_check_mark",
			priority: "3",
		},
		{
			name:     "unknown",
			status:   types.HealthStatusUnknown,
			previous: types.HealthStatusDown,
			title:    "naqerl.com@lab status changed",
			tags:     "information_source",
			priority: "3",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := notify.Notification{
				Type:          notify.TypeUptime,
				CollectorName: "lab",
				AppName:       "naqerl.com",
				Payload: notify.UptimeEntry{
					Status:   tt.status,
					Previous: tt.previous,
				},
			}

			got := buildHeaders(n)
			if got.Title != tt.title {
				t.Errorf("Title = %q, want %q", got.Title, tt.title)
			}
			if got.Tags != tt.tags {
				t.Errorf("Tags = %q, want %q", got.Tags, tt.tags)
			}
			if got.Priority != tt.priority {
				t.Errorf("Priority = %q, want %q", got.Priority, tt.priority)
			}
			if got.Click != "" {
				t.Errorf("Click = %q, want empty", got.Click)
			}
		})
	}
}

func TestBuildHeadersOtherTypes(t *testing.T) {
	tests := []struct {
		name     string
		n        notify.Notification
		title    string
		tags     string
		priority string
	}{
		{
			name: "lifecycle",
			n: notify.Notification{
				Type:          notify.TypeLifecycle,
				CollectorName: "prod",
				AppName:       "api",
				Payload:       "restart",
			},
			title:    "api@prod lifecycle: restart",
			tags:     "information_source",
			priority: "3",
		},
		{
			name:     "welcome",
			n:        notify.Notification{Type: notify.TypeWelcome, Payload: "hello"},
			title:    "Tracer welcome",
			tags:     "wave",
			priority: "3",
		},
		{
			name:     "subscription",
			n:        notify.Notification{Type: notify.TypeSubscription, Payload: "subscribed"},
			title:    "Tracer subscription",
			tags:     "white_check_mark",
			priority: "3",
		},
		{
			name: "unknown preserves type tag",
			n: notify.Notification{
				Type:          "custom",
				CollectorName: "prod",
				AppName:       "api",
				Payload:       "payload",
			},
			title:    "api@prod: custom",
			tags:     "custom",
			priority: "3",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildHeaders(tt.n)
			if got.Title != tt.title {
				t.Errorf("Title = %q, want %q", got.Title, tt.title)
			}
			if got.Tags != tt.tags {
				t.Errorf("Tags = %q, want %q", got.Tags, tt.tags)
			}
			if got.Priority != tt.priority {
				t.Errorf("Priority = %q, want %q", got.Priority, tt.priority)
			}
		})
	}
}

func TestNotifySendsHeadersAndUnchangedBody(t *testing.T) {
	var gotReq *http.Request
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
		}
		gotBody = string(body)
		gotReq = r.Clone(r.Context())
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	notifier, err := New("test", srv.URL, "tracer")
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	logURL := "https://tracer.naqerl.com/panel/collectors/prod/apps/api/logs/42"
	n := notify.Notification{
		Type:          notify.TypeAlert,
		CollectorName: "prod",
		AppName:       "api",
		Payload: notify.LogEntry{
			Message: "boom",
			LogURL:  logURL,
		},
	}

	if err := notifier.Notify(n); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	if gotReq == nil {
		t.Fatal("no request received")
	}
	if gotReq.Method != http.MethodPost {
		t.Errorf("Method = %q, want POST", gotReq.Method)
	}
	if gotReq.URL.Path != "/tracer" {
		t.Errorf("Path = %q, want /tracer", gotReq.URL.Path)
	}
	if got := gotReq.Header.Get("Content-Type"); got != "text/markdown; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := gotReq.Header.Get("Markdown"); got != "yes" {
		t.Errorf("Markdown = %q, want yes", got)
	}
	if got := gotReq.Header.Get("Title"); got != "api@prod: boom" {
		t.Errorf("Title = %q", got)
	}
	if got := gotReq.Header.Get("Tags"); got != "warning" {
		t.Errorf("Tags = %q, want warning", got)
	}
	if got := gotReq.Header.Get("Priority"); got != "4" {
		t.Errorf("Priority = %q, want 4", got)
	}
	if got := gotReq.Header.Get("Click"); got != logURL {
		t.Errorf("Click = %q, want %q", got, logURL)
	}
	if want := notify.FormatMessage(n); gotBody != want {
		t.Errorf("body mismatch:\n got: %q\nwant: %q", gotBody, want)
	}
}

func TestNotifyAlertBodyIncludesBoundedContext(t *testing.T) {
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
		}
		gotBody = string(body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	notifier, err := New("test", srv.URL, "tracer")
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	context := make(map[string]string)
	for i := 0; i < 20; i++ {
		context[fmt.Sprintf("key_%02d", i)] = strings.Repeat("y", 500)
	}
	logURL := "https://tracer.naqerl.com/panel/collectors/prod/apps/api/logs/42"
	n := notify.Notification{
		Type:          notify.TypeAlert,
		CollectorName: "prod",
		AppName:       "api",
		Payload: notify.LogEntry{
			Message: "boom " + strings.Repeat("z", 5000),
			Context: context,
			LogURL:  logURL,
		},
	}

	if err := notifier.Notify(n); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	if len(gotBody) >= 3400 {
		t.Errorf("ntfy body length = %d, want < 3400", len(gotBody))
	}
	if !strings.Contains(gotBody, "key_00: ") || !strings.Contains(gotBody, "[view log]("+logURL+")") {
		t.Errorf("body missing context or view link: %q", gotBody)
	}
	if !strings.Contains(gotBody, "boom zzz") || !strings.Contains(gotBody, "...") {
		t.Errorf("body missing truncated message: %q", gotBody)
	}
}

func TestNotifyOmitsClickForResource(t *testing.T) {
	var gotReq *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotReq = r.Clone(r.Context())
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	notifier, err := New("test", srv.URL, "tracer")
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	n := notify.Notification{
		Type:          notify.TypeResource,
		CollectorName: "cyberpass",
		Payload: notify.ResourceEntry{
			Breached: []string{"cpu"},
		},
	}

	if err := notifier.Notify(n); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	if gotReq == nil {
		t.Fatal("no request received")
	}
	if got := gotReq.Header.Get("Title"); got != "cyberpass - cpu above threshold" {
		t.Errorf("Title = %q", got)
	}
	if got := gotReq.Header.Get("Priority"); got != "3" {
		t.Errorf("Priority = %q, want 3", got)
	}
	if got := gotReq.Header.Get("Click"); got != "" {
		t.Errorf("Click = %q, want empty", got)
	}
}

func TestFromRawJSONBackwardsCompatible(t *testing.T) {
	notifier, err := FromRawJSON("legacy", `{"url":"https://ntfy.sh","topic":"topic"}`)
	if err != nil {
		t.Fatalf("FromRawJSON: %v", err)
	}
	if notifier.Type() != "ntfy" {
		t.Errorf("Type = %q, want ntfy", notifier.Type())
	}
	if notifier.Name() != "legacy" {
		t.Errorf("Name = %q, want legacy", notifier.Name())
	}
}
