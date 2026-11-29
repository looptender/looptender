package telegram

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

// StatusMessage is the small, validated ordinary-message subset used only by
// status cards. Invalid refresh evidence never rejects an unrelated update.
type StatusMessage struct {
	MessageID, ChatID, AuthorID, Date, ThreadID int64
	AuthorBot                                   bool
	RefreshData                                 string
}

func RefreshData(rec PairingRecord, registrationID string) string {
	scope := "a"
	if registrationID != "" {
		if !validRegistrationID(registrationID) {
			return ""
		}
		scope = strings.TrimPrefix(registrationID, "loop_")
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%d:%d:%s", rec.BotID, rec.AllowedUserID, rec.AllowedChatID, rec.PairedAt.UTC().Format(time.RFC3339Nano))))
	return "sf1:" + hex.EncodeToString(sum[:6]) + ":" + scope
}

func DecodeRefresh(data string) (string, bool) {
	p := strings.Split(data, ":")
	if len(p) != 3 || p[0] != "sf1" || len(p[1]) != 12 || !isLowerHex(p[1]) {
		return "", false
	}
	if p[2] == "a" {
		return "", true
	}
	id := "loop_" + p[2]
	return id, validRegistrationID(id)
}

func RefreshKeyboard(data string) []InlineKeyboardButton {
	return []InlineKeyboardButton{{Text: "Refresh", CallbackData: data}}
}

// strictObject detects duplicate fields without retaining unknown fields after
// validation. All inputs already fall under the transport response byte cap.
func strictObject(raw []byte) (map[string]json.RawMessage, bool) {
	if len(raw) == 0 || len(raw) > MaxResponseBytes {
		return nil, false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	t, err := d.Token()
	if err != nil || t != json.Delim('{') {
		return nil, false
	}
	m := map[string]json.RawMessage{}
	for d.More() {
		k, e := d.Token()
		if e != nil {
			return nil, false
		}
		key, ok := k.(string)
		if !ok {
			return nil, false
		}
		if _, exists := m[key]; exists {
			return nil, false
		}
		var v json.RawMessage
		if d.Decode(&v) != nil {
			return nil, false
		}
		m[key] = v
	}
	if _, err = d.Token(); err != nil {
		return nil, false
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, false
	}
	return m, true
}

// Canonical fields must not have aliases that the legacy struct decoder folds.
func canonicalFields(m map[string]json.RawMessage, names ...string) bool {
	for key := range m {
		for _, name := range names {
			if key != name && strings.EqualFold(key, name) {
				return false
			}
		}
	}
	return true
}
func requiredField(m map[string]json.RawMessage, key string, out any) bool {
	b, ok := m[key]
	return ok && !bytes.Equal(bytes.TrimSpace(b), []byte("null")) && json.Unmarshal(b, out) == nil
}
func optionalField(m map[string]json.RawMessage, key string, out any) bool {
	if _, ok := m[key]; !ok {
		return true
	}
	return requiredField(m, key, out)
}

// ParseStatusMessage refuses unsupported contexts, malformed identity and
// oversized keyboards locally. It never inspects human message text.
func ParseStatusMessage(raw []byte) *StatusMessage {
	m, ok := strictObject(raw)
	if !ok {
		return nil
	}
	for _, k := range []string{"business_connection_id", "guest_query_id", "sender_business_bot", "via_bot", "sender_chat", "receiver_user", "ephemeral_message_id", "is_paid_post", "forward_origin", "forward_from", "forward_from_chat", "forward_sender_name", "forward_date", "is_automatic_forward"} {
		if _, exists := m[k]; exists {
			return nil
		}
	}
	s := &StatusMessage{}
	if !requiredField(m, "message_id", &s.MessageID) || s.MessageID <= 0 || !requiredField(m, "date", &s.Date) || s.Date <= 0 {
		return nil
	}
	chat, ok := strictObject(m["chat"])
	if !ok {
		return nil
	}
	var typ string
	if !requiredField(chat, "id", &s.ChatID) || s.ChatID == 0 || !requiredField(chat, "type", &typ) || typ != "private" {
		return nil
	}
	from, ok := strictObject(m["from"])
	if !ok {
		return nil
	}
	if !requiredField(from, "id", &s.AuthorID) || s.AuthorID <= 0 || !requiredField(from, "is_bot", &s.AuthorBot) {
		return nil
	}
	var topic bool
	if !optionalField(m, "message_thread_id", &s.ThreadID) || s.ThreadID < 0 || !optionalField(m, "is_topic_message", &topic) || topic != (s.ThreadID > 0) {
		return nil
	}
	if b, exists := m["reply_markup"]; exists {
		data, valid := statusKeyboard(b)
		if !valid {
			return nil
		}
		s.RefreshData = data
	}
	return s
}

func statusKeyboard(raw []byte) (string, bool) {
	m, ok := strictObject(raw)
	if !ok {
		return "", false
	}
	var rows [][]json.RawMessage
	if !requiredField(m, "inline_keyboard", &rows) || len(rows) > 40 {
		return "", false
	}
	total, count := 0, 0
	data := ""
	for _, row := range rows {
		if len(row) > 4 {
			return "", false
		}
		total += len(row)
		if total > 80 {
			return "", false
		}
		for _, rawButton := range row {
			b, ok := strictObject(rawButton)
			if !ok {
				return "", false
			}
			var label, payload string
			if !requiredField(b, "text", &label) || len(label) > 128 || !optionalField(b, "callback_data", &payload) || len(payload) > 64 {
				return "", false
			}
			if label != "Refresh" && !strings.HasPrefix(payload, "sf") {
				continue
			}
			count++
			if count > 1 || label != "Refresh" {
				return "", false
			}
			if _, ok := DecodeRefresh(payload); !ok {
				return "", false
			}
			for key, v := range b {
				switch key {
				case "text", "callback_data":
				case "style", "icon_custom_emoji_id":
					var value string
					if bytes.Equal(bytes.TrimSpace(v), []byte("null")) || json.Unmarshal(v, &value) != nil || len(value) > 128 {
						return "", false
					}
				default:
					return "", false
				}
			}
			data = payload
		}
	}
	return data, true
}

// UnmarshalJSON preserves legacy decoding for controls. Additional strict
// evidence is advisory to the status path only, never a batch-wide parser gate.
func (u *Update) UnmarshalJSON(raw []byte) error {
	type plain Update
	var p plain
	var loose struct {
		Callback json.RawMessage `json:"callback_query"`
		Message  json.RawMessage `json:"message"`
	}
	_ = json.Unmarshal(raw, &loose)
	var cb struct {
		Data string `json:"data"`
	}
	_ = json.Unmarshal(loose.Callback, &cb)
	refresh := strings.HasPrefix(cb.Data, "sf")
	if err := json.Unmarshal(raw, &p); err != nil {
		if refresh {
			*u = Update{}
			top, valid := strictObject(raw)
			if valid {
				_ = requiredField(top, "update_id", &u.UpdateID)
			}
			return nil
		}
		return err
	}
	*u = Update(p)
	top, ok := strictObject(raw)
	if !ok || !canonicalFields(top, "update_id", "callback_query", "message") {
		return nil
	}
	if b, exists := top["message"]; exists {
		u.StatusMessage = ParseStatusMessage(b)
	}
	if b, exists := top["callback_query"]; exists {
		c, ok := strictObject(b)
		if !ok || !canonicalFields(c, "id", "data", "from", "message", "inline_message_id", "game_short_name") {
			return nil
		}
		if _, exists := c["inline_message_id"]; exists {
			return nil
		}
		if _, exists := c["game_short_name"]; exists {
			return nil
		}
		// Require canonical callback identity, including duplicate-free sender.
		var id, data string
		if !requiredField(c, "id", &id) || len(id) == 0 || len(id) > 256 || !requiredField(c, "data", &data) {
			return nil
		}
		from, ok := strictObject(c["from"])
		if !ok || !canonicalFields(from, "id", "is_bot") {
			return nil
		}
		var who int64
		var bot bool
		if !requiredField(from, "id", &who) || !requiredField(from, "is_bot", &bot) {
			return nil
		}
		legacy := u.CallbackQuery
		if legacy == nil || legacy.ID != id || legacy.Data != data || legacy.From.ID != who || legacy.From.IsBot != bot {
			return nil
		}
		u.CallbackStatus = ParseStatusMessage(c["message"])
	}
	return nil
}
