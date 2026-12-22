package telegram

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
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
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseConfig(tt.raw)
			if err != nil {
				t.Fatalf("parseConfig: %v", err)
			}
			if got != tt.want {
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
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(srv.Close)

			bot, err := tgbotapi.NewBotAPIWithClient("123:abc", srv.URL+"/bot%s/%s", srv.Client())
			if err != nil {
				t.Fatalf("NewBotAPIWithAPIEndpoint: %v", err)
			}
			n := newNotifier("tg", bot, -1002639407388, tt.threadID)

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
		t.Fatalf("NewBotAPIWithAPIEndpoint: %v", err)
	}
	n := newNotifier("tg", bot, -1002639407388, 3753)
	err = n.Notify(notify.Notification{Type: notify.TypeWelcome, Payload: "hello"})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "message thread not found") {
		t.Errorf("error = %q, want Telegram reason", err.Error())
	}
}
