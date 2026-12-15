package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type EditMessageTextRequest struct {
	ChatID             int64                 `json:"chat_id"`
	MessageID          int64                 `json:"message_id"`
	Text               string                `json:"text"`
	LinkPreviewOptions *LinkPreviewOptions   `json:"link_preview_options"`
	ReplyMarkup        *InlineKeyboardMarkup `json:"reply_markup"`
}

type EditedMessage struct{ StatusMessage }

func (c *Client) EditMessageText(ctx context.Context, req EditMessageTextRequest, expected StatusMessage, now time.Time) (EditedMessage, error) {
	bad := func() (EditedMessage, error) {
		return EditedMessage{}, fmt.Errorf("%w: editMessageText target unconfirmed", ErrProtocol)
	}
	if req.ChatID == 0 || req.MessageID <= 0 || req.ChatID != expected.ChatID || req.MessageID != expected.MessageID || !expected.AuthorBot || expected.Date <= 0 || expected.Date > now.Unix() || strings.TrimSpace(req.Text) == "" || req.ReplyMarkup == nil {
		return bad()
	}
	req.Text = TruncateRunes(req.Text, MaxMessageRunes)
	req.LinkPreviewOptions = &LinkPreviewOptions{IsDisabled: true}
	var raw json.RawMessage
	if err := c.call(ctx, "editMessageText", req, &raw); err != nil {
		return EditedMessage{}, err
	}
	got := ParseStatusMessage(raw)
	if got == nil || got.ChatID != expected.ChatID || got.MessageID != expected.MessageID || got.ThreadID != expected.ThreadID || got.AuthorID != expected.AuthorID || !got.AuthorBot || got.Date != expected.Date {
		return bad()
	}
	return EditedMessage{*got}, nil
}

func (c *Client) ClearKeyboard(ctx context.Context, chatID, messageID int64) error {
	if chatID == 0 || messageID <= 0 {
		return fmt.Errorf("%w: editMessageReplyMarkup target unconfirmed", ErrProtocol)
	}
	var raw json.RawMessage
	return c.call(ctx, "editMessageReplyMarkup", struct {
		ChatID      int64                `json:"chat_id"`
		MessageID   int64                `json:"message_id"`
		ReplyMarkup InlineKeyboardMarkup `json:"reply_markup"`
	}{chatID, messageID, InlineKeyboardMarkup{InlineKeyboard: [][]InlineKeyboardButton{}}}, &raw)
}
