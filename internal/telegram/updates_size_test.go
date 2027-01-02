package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestGetUpdatesGetsPastAnOversizedBatch(t *testing.T) {
	text := strings.Repeat("x", MaxResponseBytes/2+1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req GetUpdatesRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		n := 2
		if req.Limit > 0 && req.Limit < n {
			n = req.Limit
		}
		var updates []string
		for i := range n {
			updates = append(updates, fmt.Sprintf(`{"update_id":%d,"message":{"message_id":1,"chat":{"id":1},"text":%q}}`, i+1, text))
		}
		fmt.Fprintf(w, `{"ok":true,"result":[%s]}`, strings.Join(updates, ","))
	}))
	defer srv.Close()
	c, err := NewClient(ClientConfig{Token: "1:fictional", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.GetUpdates(context.Background(), GetUpdatesRequest{Offset: 1, Limit: 20})
	if err != nil || len(got) != 1 || got[0].UpdateID != 1 {
		t.Fatalf("GetUpdates = %d updates, %v", len(got), err)
	}
}

func TestGetUpdatesReturnsToTheNormalSizeAndSkipsNothing(t *testing.T) {
	texts := []string{strings.Repeat("x", MaxResponseBytes/2+1), strings.Repeat("x", MaxResponseBytes/2+1), "three", "four"}
	var limits []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req GetUpdatesRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		limits = append(limits, req.Limit)
		var updates []string
		for i := int(req.Offset); i <= len(texts) && len(updates) < req.Limit; i++ {
			updates = append(updates, fmt.Sprintf(`{"update_id":%d,"message":{"message_id":1,"chat":{"id":1},"text":%q}}`, i, texts[i-1]))
		}
		fmt.Fprintf(w, `{"ok":true,"result":[%s]}`, strings.Join(updates, ","))
	}))
	defer srv.Close()
	c, err := NewClient(ClientConfig{Token: "1:fictional", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	var seen []int64
	offset := int64(1)
	for range 2 {
		got, err := c.GetUpdates(context.Background(), GetUpdatesRequest{Offset: offset, Limit: 20})
		if err != nil {
			t.Fatal(err)
		}
		for _, u := range got {
			seen = append(seen, int64(u.UpdateID))
			offset = int64(u.UpdateID) + 1
		}
	}
	if !slices.Equal(seen, []int64{1, 2, 3, 4}) || !slices.Equal(limits, []int{20, 1, 20}) {
		t.Fatalf("updates %v, limits %v", seen, limits)
	}
}
