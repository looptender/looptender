package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func refreshRecord() PairingRecord {
	return PairingRecord{SchemaVersion: 1, BotID: 100001, BotUsername: "example_bot", AllowedUserID: 7001, AllowedChatID: 7001, Mode: ModeAlerts, PairedAt: time.Unix(100, 0).UTC(), UpdatedAt: time.Unix(100, 0).UTC()}
}
func refreshWire(data string) map[string]any {
	return map[string]any{"message_id": 44, "date": 100, "chat": map[string]any{"id": 7001, "type": "private"}, "from": map[string]any{"id": 100001, "is_bot": true}, "reply_markup": map[string]any{"inline_keyboard": [][]map[string]any{{{"text": "Refresh", "callback_data": data}}}}}
}
func refreshJSON(v any) []byte { b, _ := json.Marshal(v); return b }

func TestTelegramRefreshCodecAndCardEvidence(t *testing.T) {
	rec := refreshRecord()
	data := RefreshData(rec, "")
	if scope, ok := DecodeRefresh(data); !ok || scope != "" {
		t.Fatal(data)
	}
	id := "loop_0123456789abcdef0123456789abcdef"
	if got, ok := DecodeRefresh(RefreshData(rec, id)); !ok || got != id {
		t.Fatal(got)
	}
	for _, bad := range []string{"sf1:", data + ":x", strings.ToUpper(data), strings.Repeat("x", 65), "sf1:0123456789ab:../path"} {
		if _, ok := DecodeRefresh(bad); ok {
			t.Fatal(bad)
		}
	}
	for _, test := range []struct {
		name   string
		mutate func(map[string]any)
		valid  bool
	}{
		{"matching", func(m map[string]any) {}, true},
		{"alert without keyboard", func(m map[string]any) { delete(m, "reply_markup"); m["text"] = "Example alert" }, false},
		{"help without keyboard", func(m map[string]any) { delete(m, "reply_markup"); m["text"] = "Help" }, false},
		{"control only", func(m map[string]any) {
			m["reply_markup"] = map[string]any{"inline_keyboard": [][]map[string]any{{{"text": "Pause example", "callback_data": "p:" + id}}}}
		}, false},
		{"conflicting", func(m map[string]any) {
			m["reply_markup"] = map[string]any{"inline_keyboard": [][]map[string]any{{{"text": "Refresh", "callback_data": data}, {"text": "Refresh", "callback_data": data}}}}
		}, false},
		{"alternate action", func(m map[string]any) {
			m["reply_markup"] = map[string]any{"inline_keyboard": [][]map[string]any{{{"text": "Refresh", "callback_data": data, "url": "https://example.com"}}}}
		}, false},
		{"unknown action", func(m map[string]any) {
			m["reply_markup"] = map[string]any{"inline_keyboard": [][]map[string]any{{{"text": "Refresh", "callback_data": data, "new_action": nil}}}}
		}, false},
		{"presentation metadata", func(m map[string]any) {
			m["reply_markup"] = map[string]any{"inline_keyboard": [][]map[string]any{{{"text": "Refresh", "callback_data": data, "style": "primary", "icon_custom_emoji_id": "123"}}}}
		}, true},
		{"oversize rows", func(m map[string]any) {
			m["reply_markup"] = map[string]any{"inline_keyboard": make([][]map[string]any, 41)}
		}, false},
		{"oversize label", func(m map[string]any) {
			m["reply_markup"] = map[string]any{"inline_keyboard": [][]map[string]any{{{"text": strings.Repeat("x", 129), "callback_data": data}}}}
		}, false},
		{"missing chat", func(m map[string]any) { delete(m, "chat") }, false},
		{"null date", func(m map[string]any) { m["date"] = nil }, false},
		{"group", func(m map[string]any) { m["chat"] = map[string]any{"id": 7001, "type": "group"} }, false},
		{"missing topic flag", func(m map[string]any) { m["message_thread_id"] = 9 }, false},
		{"null topic", func(m map[string]any) { m["message_thread_id"] = nil }, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := refreshWire(data)
			test.mutate(m)
			s := ParseStatusMessage(refreshJSON(m))
			got := s != nil && s.RefreshData == data
			if got != test.valid {
				t.Fatalf("valid=%t: %+v", got, s)
			}
		})
	}
	for _, field := range []string{"business_connection_id", "guest_query_id", "sender_business_bot", "via_bot", "sender_chat", "receiver_user", "ephemeral_message_id", "is_paid_post", "forward_origin"} {
		m := refreshWire(data)
		m[field] = nil
		if ParseStatusMessage(refreshJSON(m)) != nil {
			t.Fatal(field)
		}
	}
	raw := strings.Replace(string(refreshJSON(refreshWire(data))), `"message_id":44`, `"message_id":44,"message_id":45`, 1)
	if ParseStatusMessage([]byte(raw)) != nil {
		t.Fatal("duplicate identity accepted")
	}
}

func TestTelegramRefreshMalformedUpdateDoesNotPoisonBatch(t *testing.T) {
	data := RefreshData(refreshRecord(), "")
	for _, message := range []string{`{"message_id":"bad"}`, string(refreshJSON(map[string]any{"reply_markup": strings.Repeat("x", 2000)})), string(refreshJSON(refreshWire(data)))} {
		raw := fmt.Sprintf(`[{"update_id":11,"callback_query":{"id":"example-refresh","from":{"id":7001,"is_bot":false},"data":%q,"message":%s}},{"update_id":12,"callback_query":{"id":"example-stop","from":{"id":7001,"is_bot":false},"data":"s:loop_0123456789abcdef0123456789abcdef","message":{"message_id":50,"date":100,"is_topic_message":"malformed unrelated metadata","chat":{"id":7001,"type":"private"}}}}]`, data, message)
		var updates []Update
		if err := json.Unmarshal([]byte(raw), &updates); err != nil {
			t.Fatal(err)
		}
		if len(updates) != 2 || updates[1].CallbackQuery == nil || !strings.HasPrefix(updates[1].CallbackQuery.Data, "s:") {
			t.Fatal("control lost")
		}
	}
}

func TestTelegramRefreshEditExactResponse(t *testing.T) {
	data := RefreshData(refreshRecord(), "")
	now := time.Unix(200, 0)
	for _, tc := range []struct {
		name   string
		mutate func(map[string]any)
		raw    string
		topic  bool
		ok     bool
	}{
		{name: "exact main", ok: true}, {name: "exact topic", topic: true, ok: true},
		{name: "wrong chat", mutate: func(m map[string]any) { m["chat"] = map[string]any{"id": 7002, "type": "private"} }},
		{name: "missing chat", mutate: func(m map[string]any) { delete(m, "chat") }},
		{name: "wrong message", mutate: func(m map[string]any) { m["message_id"] = 45 }},
		{name: "wrong topic", topic: true, mutate: func(m map[string]any) { m["message_thread_id"] = 10 }},
		{name: "missing topic", topic: true, mutate: func(m map[string]any) { delete(m, "message_thread_id"); delete(m, "is_topic_message") }},
		{name: "null topic", mutate: func(m map[string]any) { m["message_thread_id"] = nil }},
		{name: "wrong author", mutate: func(m map[string]any) { m["from"] = map[string]any{"id": 100002, "is_bot": true} }},
		{name: "wrong date", mutate: func(m map[string]any) { m["date"] = 101 }},
		{name: "unsupported context", mutate: func(m map[string]any) { m["guest_query_id"] = "example" }},
		{name: "boolean", raw: "true"}, {name: "null", raw: "null"}, {name: "malformed", raw: "{"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := refreshWire(data)
			if tc.topic {
				m["message_thread_id"] = 9
				m["is_topic_message"] = true
			}
			expected := *ParseStatusMessage(refreshJSON(m))
			if tc.mutate != nil {
				tc.mutate(m)
			}
			result := string(refreshJSON(m))
			if tc.raw != "" {
				result = tc.raw
			}
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if !strings.HasSuffix(r.URL.Path, "/editMessageText") {
					t.Error(r.URL.Path)
				}
				var req map[string]any
				_ = json.NewDecoder(r.Body).Decode(&req)
				if req["message_thread_id"] != nil || req["inline_message_id"] != nil {
					t.Error("unsupported edit parameter")
				}
				fmt.Fprintf(w, `{"ok":true,"result":%s}`, result)
			}))
			defer srv.Close()
			c, err := NewClient(ClientConfig{Token: "123456789:EXAMPLE_REFRESH_TOKEN", BaseURL: srv.URL})
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.EditMessageText(context.Background(), EditMessageTextRequest{ChatID: 7001, MessageID: 44, Text: "Example saved status", ReplyMarkup: &InlineKeyboardMarkup{InlineKeyboard: [][]InlineKeyboardButton{RefreshKeyboard(data)}}}, expected, now)
			if (err == nil) != tc.ok || calls != 1 {
				t.Fatalf("err=%v calls=%d", err, calls)
			}
		})
	}
}

func TestTelegramRefreshPickDataNamesOneScopeOfOnePairing(t *testing.T) {
	rec := PairingRecord{BotID: 100001, AllowedUserID: 7001, AllowedChatID: 7001, PairedAt: time.Unix(1795000000, 0)}
	const id = "loop_0123456789abcdef0123456789abcdef"
	for _, scope := range []string{"", id} {
		data := PickData(rec, scope)
		if len(data) > MaxCallbackDataBytes || !strings.HasPrefix(data, "sl1:") {
			t.Fatalf("pick data %q", data)
		}
		if got, ok := DecodePick(data); !ok || got != scope {
			t.Fatalf("DecodePick(%q) = %q %t", data, got, ok)
		}
		if _, ok := DecodeRefresh(data); ok {
			t.Fatalf("pick data %q reads as a refresh", data)
		}
		if strings.TrimPrefix(data, "sl1:") != strings.TrimPrefix(RefreshData(rec, scope), "sf1:") {
			t.Fatalf("pick and refresh disagree on the pairing for %q", scope)
		}
	}
	other := rec
	other.PairedAt = other.PairedAt.Add(time.Second)
	if PickData(other, id) == PickData(rec, id) {
		t.Fatal("a new pairing keeps the old pick data")
	}
	for _, bad := range []string{"", "sl1:a", "sl1:00000000000g:a", "sl1:000000000000:loop_x", "sf1:000000000000:a", PickData(rec, "loop_bad")} {
		if _, ok := DecodePick(bad); ok {
			t.Fatalf("DecodePick(%q) accepted", bad)
		}
	}
}
