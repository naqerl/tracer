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
	Token           string `json:"token"`
	ChatID          int64  `json:"chat_id"`
	MessageThreadID int64  `json:"message_thread_id,omitempty"`
}

// Notifier sends notifications via Telegram.
type Notifier struct {
	name            string
	bot             *tgbotapi.BotAPI
	chatID          int64
	messageThreadID int64
}

// New creates a new Telegram notifier.
func New(name, token string, chatID, messageThreadID int64) (*Notifier, error) {
	if err := validateConfig(Config{Token: token, ChatID: chatID, MessageThreadID: messageThreadID}); err != nil {
		return nil, err
	}

	bot, err := tgbotapi.NewBotAPI(token)
	if err != nil {
		return nil, fmt.Errorf("create telegram bot: %w", err)
	}

	return newNotifier(name, bot, chatID, messageThreadID), nil
}

func newNotifier(name string, bot *tgbotapi.BotAPI, chatID, messageThreadID int64) *Notifier {
	return &Notifier{
		name:            name,
		bot:             bot,
		chatID:          chatID,
		messageThreadID: messageThreadID,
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

// Notify sends a notification rendered from the structured data.
func (t *Notifier) Notify(n notify.Notification) error {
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
	return New(name, cfg.Token, cfg.ChatID, cfg.MessageThreadID)
}

func parseConfig(config string) (Config, error) {
	var cfg Config
	if err := json.Unmarshal([]byte(config), &cfg); err != nil {
		return Config{}, fmt.Errorf("parse telegram config: %w", err)
	}
	if err := validateConfig(cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func validateConfig(cfg Config) error {
	if strings.TrimSpace(cfg.Token) == "" {
		return fmt.Errorf("telegram token is required")
	}
	if cfg.ChatID == 0 {
		return fmt.Errorf("telegram chat_id is required")
	}
	if cfg.MessageThreadID < 0 {
		return fmt.Errorf("telegram message_thread_id must not be negative")
	}
	return nil
}
