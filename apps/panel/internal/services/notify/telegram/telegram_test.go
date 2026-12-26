package telegram

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"tracer/apps/panel/internal/services/notify"
)

func TestParseConfig(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want Config
	}{
		{
			name: "without thread id",
			raw:  `{"token":"123:abc","chat_id":-1001616914662}`,
			want: Config{Token: "123:abc", ChatID: -1001616914662},
		},
		{
			name: "with thread id",
			raw:  `{"token":"123:abc","chat_id":-1002639407388,"message_thread_id":3753}`,
			want: Config{Token: "123:abc", ChatID: -1002639407388, MessageThreadID: 3753},
		},
		{
			name: "with notification type and collector filters",
			raw:  `{"token":" 123:abc ","chat_id":-1002639407388,"message_thread_id":3753,"notification_types":[" UPTIME "],"collectors":[" cyberpass ","office"]}`,
			want: Config{Token: "123:abc", ChatID: -1002639407388, MessageThreadID: 3753, NotificationTypes: []string{"uptime"}, Collectors: []string{"cyberpass", "office"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseConfig(tt.raw)
			if err != nil {
				t.Fatalf("parseConfig: %v", err)
			}
			if got.Token != tt.want.Token || got.ChatID != tt.want.ChatID || got.MessageThreadID != tt.want.MessageThreadID ||
				strings.Join(got.NotificationTypes, ",") != strings.Join(tt.want.NotificationTypes, ",") ||
				strings.Join(got.Collectors, ",") != strings.Join(tt.want.Collectors, ",") {
				t.Errorf("parseConfig = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseConfigRejectsInvalid(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "invalid JSON", raw: `{`, want: "parse telegram config"},
		{name: "missing token", raw: `{"chat_id":-100123}`, want: "token"},
		{name: "blank token", raw: `{"token":"   ","chat_id":-100123}`, want: "token"},
		{name: "missing chat id", raw: `{"token":"123:abc"}`, want: "chat_id"},
		{name: "negative thread id", raw: `{"token":"123:abc","chat_id":-100123,"message_thread_id":-1}`, want: "message_thread_id"},
		{name: "thread id wrong type", raw: `{"token":"123:abc","chat_id":-100123,"message_thread_id":"3753"}`, want: "parse telegram config"},
		{name: "unknown notification type", raw: `{"token":"123:abc","chat_id":-100123,"notification_types":["bogus"]}`, want: "unknown telegram notification type"},
		{name: "empty collector filter", raw: `{"token":"123:abc","chat_id":-100123,"collectors":["  "]}`, want: "collector filter"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseConfig(tt.raw)
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to contain %q", err.Error(), tt.want)
			}
		})
	}
}

func TestNotifySendsMessageThreadIDWhenSet(t *testing.T) {
	tests := []struct {
		name     string
		threadID int64
		want     string
	}{
		{name: "without thread id", threadID: 0, want: ""},
		{name: "with thread id", threadID: 3753, want: "3753"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			var payload url.Values
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/getMe"):
					w.Header().Set("Content-Type", "application/json")
					_, _ = fmt.Fprint(w, `{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"tracer","username":"tracer_bot"}}`)
				case strings.HasSuffix(r.URL.Path, "/sendMessage"):
					if err := r.ParseForm(); err != nil {
						t.Errorf("ParseForm: %v", err)
					}
					mu.Lock()
					payload = r.PostForm
					mu.Unlock()
					w.Header().Set("Content-Type", "application/json")
					_, _ = fmt.Fprint(w, `{"ok":true,"result":{"message_id":42,"date":0,"chat":{"id":-1002639407388}}}`)
				case strings.HasSuffix(r.URL.Path, "/sendChatAction"):
					w.Header().Set("Content-Type", "application/json")
					_, _ = fmt.Fprint(w, `{"ok":true,"result":true}`)
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(srv.Close)

			bot, err := tgbotapi.NewBotAPIWithClient("123:abc", srv.URL+"/bot%s/%s", srv.Client())
			if err != nil {
				t.Fatalf("NewBotAPIWithClient: %v", err)
			}
			n := newNotifier("tg", bot, Config{ChatID: -1002639407388, MessageThreadID: tt.threadID})

			err = n.Notify(notify.Notification{
				Type:          notify.TypeUptime,
				CollectorName: "cyberpass",
				AppName:       "backend-production",
				Payload:       notify.UptimeEntry{Status: "down", Previous: "up"},
			})
			if err != nil {
				t.Fatalf("Notify: %v", err)
			}

			mu.Lock()
			defer mu.Unlock()
			if payload == nil {
				t.Fatal("sendMessage was not called")
			}
			if got := payload.Get("chat_id"); got != "-1002639407388" {
				t.Errorf("chat_id = %q", got)
			}
			if got := payload.Get("parse_mode"); got != "MarkdownV2" {
				t.Errorf("parse_mode = %q", got)
			}
			if got := payload.Get("message_thread_id"); got != tt.want {
				t.Errorf("message_thread_id = %q, want %q", got, tt.want)
			}
			if !strings.Contains(payload.Get("text"), "backend\\-production@cyberpass") {
				t.Errorf("text = %q, want target header", payload.Get("text"))
			}
		})
	}
}

func TestNotifyAlertRendersContext(t *testing.T) {
	var mu sync.Mutex
	var payload url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"tracer","username":"tracer_bot"}}`)
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			mu.Lock()
			payload = r.PostForm
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"ok":true,"result":{"message_id":42,"date":0,"chat":{"id":-1002639407388}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	bot, err := tgbotapi.NewBotAPIWithClient("123:abc", srv.URL+"/bot%s/%s", srv.Client())
	if err != nil {
		t.Fatalf("NewBotAPIWithClient: %v", err)
	}
	n := newNotifier("tg", bot, Config{ChatID: -1002639407388})

	err = n.Notify(notify.Notification{
		Type:          notify.TypeAlert,
		CollectorName: "cyberpass",
		AppName:       "backend-production",
		Payload: notify.LogEntry{
			Message: "PayKeeper token request returned an error",
			Context: map[string]string{"paykeeper_status": "503"},
		},
	})
	if err != nil {
		t.Fatalf("Notify: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if payload == nil {
		t.Fatal("sendMessage was not called")
	}
	text := payload.Get("text")
	if !strings.Contains(text, "paykeeper") || !strings.Contains(text, "503") {
		t.Errorf("text missing context: %q", text)
	}
}

func TestNotifyFiltersByTypeAndCollector(t *testing.T) {
	var sends atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_, _ = fmt.Fprint(w, `{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"tracer","username":"tracer_bot"}}`)
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			sends.Add(1)
			_, _ = fmt.Fprint(w, `{"ok":true,"result":{"message_id":42,"date":0,"chat":{"id":-1002639407388}}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	bot, err := tgbotapi.NewBotAPIWithClient("123:abc", srv.URL+"/bot%s/%s", srv.Client())
	if err != nil {
		t.Fatalf("NewBotAPIWithClient: %v", err)
	}
	n := newNotifier("tg", bot, Config{
		ChatID:            -1002639407388,
		MessageThreadID:   3753,
		NotificationTypes: []string{"uptime"},
		Collectors:        []string{"cyberpass", "office"},
	})

	tests := []struct {
		name string
		n    notify.Notification
		want bool
	}{
		{
			name: "cyberpass uptime",
			n:    notify.Notification{Type: notify.TypeUptime, CollectorName: "cyberpass", AppName: "backend-production", Payload: notify.UptimeEntry{Status: "down", Previous: "up"}},
			want: true,
		},
		{
			name: "office uptime",
			n:    notify.Notification{Type: notify.TypeUptime, CollectorName: "office", AppName: "pg-replica", Payload: notify.UptimeEntry{Status: "up", Previous: "down"}},
			want: true,
		},
		{
			name: "lab uptime filtered",
			n:    notify.Notification{Type: notify.TypeUptime, CollectorName: "lab", AppName: "barse", Payload: notify.UptimeEntry{Status: "down", Previous: "up"}},
			want: false,
		},
		{
			name: "cyberpass log alert filtered",
			n:    notify.Notification{Type: notify.TypeAlert, CollectorName: "cyberpass", AppName: "backend-production", Payload: notify.LogEntry{Message: "boom"}},
			want: false,
		},
		{
			name: "office resource alert filtered",
			n:    notify.Notification{Type: notify.TypeResource, CollectorName: "office", Payload: notify.ResourceEntry{Breached: []string{"cpu"}}},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := sends.Load()
			if err := n.Notify(tt.n); err != nil {
				t.Fatalf("Notify: %v", err)
			}
			sent := sends.Load() > before
			if sent != tt.want {
				t.Errorf("sent = %v, want %v", sent, tt.want)
			}
		})
	}
}

func TestFromRawJSONWiresFilters(t *testing.T) {
	var sends atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_, _ = fmt.Fprint(w, `{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"tracer","username":"tracer_bot"}}`)
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			sends.Add(1)
			_, _ = fmt.Fprint(w, `{"ok":true,"result":{"message_id":42,"date":0,"chat":{"id":-1002639407388}}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	bot, err := tgbotapi.NewBotAPIWithClient("123:abc", srv.URL+"/bot%s/%s", srv.Client())
	if err != nil {
		t.Fatalf("NewBotAPIWithClient: %v", err)
	}
	original := newBotAPI
	newBotAPI = func(string) (*tgbotapi.BotAPI, error) { return bot, nil }
	t.Cleanup(func() { newBotAPI = original })

	notifier, err := FromRawJSON("tg", `{"token":"123:abc","chat_id":-1002639407388,"message_thread_id":3753,"notification_types":["uptime"],"collectors":["cyberpass","office"]}`)
	if err != nil {
		t.Fatalf("FromRawJSON: %v", err)
	}

	if err := notifier.Notify(notify.Notification{Type: notify.TypeResource, CollectorName: "cyberpass", Payload: notify.ResourceEntry{Breached: []string{"cpu"}}}); err != nil {
		t.Fatalf("Notify filtered type: %v", err)
	}
	if sends.Load() != 0 {
		t.Fatalf("filtered notification was sent")
	}
	if err := notifier.Notify(notify.Notification{Type: notify.TypeUptime, CollectorName: "office", AppName: "pg-replica", Payload: notify.UptimeEntry{Status: "down", Previous: "up"}}); err != nil {
		t.Fatalf("Notify matching: %v", err)
	}
	if sends.Load() != 1 {
		t.Fatalf("sends = %d, want 1", sends.Load())
	}
}

func TestValidateChecksChatAndThread(t *testing.T) {
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_, _ = fmt.Fprint(w, `{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"tracer","username":"tracer_bot"}}`)
		case strings.HasSuffix(r.URL.Path, "/sendChatAction"):
			_ = r.ParseForm()
			got = r.PostForm
			_, _ = fmt.Fprint(w, `{"ok":true,"result":true}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	bot, err := tgbotapi.NewBotAPIWithClient("123:abc", srv.URL+"/bot%s/%s", srv.Client())
	if err != nil {
		t.Fatalf("NewBotAPIWithClient: %v", err)
	}
	n := newNotifier("tg", bot, Config{ChatID: -1002639407388, MessageThreadID: 3753})
	if err := n.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if got.Get("chat_id") != "-1002639407388" || got.Get("message_thread_id") != "3753" || got.Get("action") != "typing" {
		t.Errorf("sendChatAction payload = %v", got)
	}
}

func TestNotifyReturnsTelegramError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_, _ = fmt.Fprint(w, `{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"tracer","username":"tracer_bot"}}`)
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			_, _ = fmt.Fprint(w, `{"ok":false,"error_code":400,"description":"Bad Request: message thread not found"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	bot, err := tgbotapi.NewBotAPIWithClient("123:abc", srv.URL+"/bot%s/%s", srv.Client())
	if err != nil {
		t.Fatalf("NewBotAPIWithClient: %v", err)
	}
	n := newNotifier("tg", bot, Config{ChatID: -1002639407388, MessageThreadID: 3753})
	err = n.Notify(notify.Notification{Type: notify.TypeWelcome, Payload: "hello"})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "message thread not found") {
		t.Errorf("error = %q, want Telegram reason", err.Error())
	}
}
