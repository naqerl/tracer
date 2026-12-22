package telegram

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/ai-shift/tgmd"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"tracer/apps/panel/internal/services/notify"
)

// Config represents Telegram notifier configuration.
type Config struct {
	Token             string   `json:"token"`
	ChatID            int64    `json:"chat_id"`
	MessageThreadID   int64    `json:"message_thread_id,omitempty"`
	NotificationTypes []string `json:"notification_types,omitempty"`
	Collectors        []string `json:"collectors,omitempty"`
}

var newBotAPI = tgbotapi.NewBotAPI

// Notifier sends notifications via Telegram.
type Notifier struct {
	name              string
	bot               *tgbotapi.BotAPI
	chatID            int64
	messageThreadID   int64
	notificationTypes map[string]struct{}
	collectors        map[string]struct{}
}

// New creates a new Telegram notifier.
func New(name, token string, chatID, messageThreadID int64, notificationTypes, collectors []string) (*Notifier, error) {
	cfg := Config{
		Token:             token,
		ChatID:            chatID,
		MessageThreadID:   messageThreadID,
		NotificationTypes: notificationTypes,
		Collectors:        collectors,
	}
	normalizeConfig(&cfg)
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}

	bot, err := newBotAPI(cfg.Token)
	if err != nil {
		return nil, fmt.Errorf("create telegram bot: %w", err)
	}

	return newNotifier(name, bot, cfg), nil
}

func newNotifier(name string, bot *tgbotapi.BotAPI, cfg Config) *Notifier {
	return &Notifier{
		name:              name,
		bot:               bot,
		chatID:            cfg.ChatID,
		messageThreadID:   cfg.MessageThreadID,
		notificationTypes: stringSet(cfg.NotificationTypes),
		collectors:        stringSet(cfg.Collectors),
	}
}

// Type returns the notifier type.
func (t *Notifier) Type() string {
	return "telegram"
}

// Name returns the notifier name.
func (t *Notifier) Name() string {
	return t.name
}

// Validate checks that the bot can address the configured chat and topic.
func (t *Notifier) Validate() error {
	params := tgbotapi.Params{
		"chat_id": strconv.FormatInt(t.chatID, 10),
		"action":  "typing",
	}
	if t.messageThreadID != 0 {
		params["message_thread_id"] = strconv.FormatInt(t.messageThreadID, 10)
	}

	if _, err := t.bot.MakeRequest("sendChatAction", params); err != nil {
		return fmt.Errorf("could not validate telegram chat: %w", err)
	}
	return nil
}

// Notify sends a notification rendered from the structured data.
func (t *Notifier) Notify(n notify.Notification) error {
	if !t.allows(n) {
		return nil
	}

	telegramText := tgmd.Telegramify(notify.FormatMessage(n))

	params := tgbotapi.Params{
		"chat_id":    strconv.FormatInt(t.chatID, 10),
		"text":       telegramText,
		"parse_mode": "MarkdownV2",
	}
	if t.messageThreadID != 0 {
		params["message_thread_id"] = strconv.FormatInt(t.messageThreadID, 10)
	}

	if _, err := t.bot.MakeRequest("sendMessage", params); err != nil {
		return fmt.Errorf("could not send telegram message: %w", err)
	}
	return nil
}

// FromRawJSON creates a Telegram notifier from config string (JSON).
func FromRawJSON(name, config string) (notify.Notifier, error) {
	cfg, err := parseConfig(config)
	if err != nil {
		return nil, err
	}
	return New(name, cfg.Token, cfg.ChatID, cfg.MessageThreadID, cfg.NotificationTypes, cfg.Collectors)
}

func parseConfig(config string) (Config, error) {
	var cfg Config
	if err := json.Unmarshal([]byte(config), &cfg); err != nil {
		return Config{}, fmt.Errorf("parse telegram config: %w", err)
	}
	normalizeConfig(&cfg)
	if err := validateConfig(cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func normalizeConfig(cfg *Config) {
	cfg.Token = strings.TrimSpace(cfg.Token)
	for i, typ := range cfg.NotificationTypes {
		cfg.NotificationTypes[i] = strings.ToLower(strings.TrimSpace(typ))
	}
	for i, collector := range cfg.Collectors {
		cfg.Collectors[i] = strings.TrimSpace(collector)
	}
}

func validateConfig(cfg Config) error {
	if cfg.Token == "" {
		return fmt.Errorf("telegram token is required")
	}
	if cfg.ChatID == 0 {
		return fmt.Errorf("telegram chat_id is required")
	}
	if cfg.MessageThreadID < 0 {
		return fmt.Errorf("telegram message_thread_id must not be negative")
	}
	for _, typ := range cfg.NotificationTypes {
		switch notify.NotificationType(typ) {
		case notify.TypeAlert, notify.TypeLifecycle, notify.TypeResource, notify.TypeWelcome, notify.TypeSubscription, notify.TypeUptime:
		default:
			return fmt.Errorf("unknown telegram notification type %q", typ)
		}
	}
	for _, collector := range cfg.Collectors {
		if collector == "" {
			return fmt.Errorf("telegram collector filter must not be empty")
		}
	}
	return nil
}

func stringSet(values []string) map[string]struct{} {
	if len(values) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		set[value] = struct{}{}
	}
	return set
}

func (t *Notifier) allows(n notify.Notification) bool {
	if len(t.notificationTypes) > 0 {
		if _, ok := t.notificationTypes[string(n.Type)]; !ok {
			return false
		}
	}
	if len(t.collectors) > 0 {
		if _, ok := t.collectors[n.CollectorName]; !ok {
			return false
		}
	}
	return true
}
