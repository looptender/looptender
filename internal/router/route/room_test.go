package route

import (
	"testing"
	"time"
)

func TestRoomOfUsesTheRoutersThresholds(t *testing.T) {
	now := time.Date(2030, 1, 7, 12, 0, 0, 0, time.UTC)
	set := Defaults()
	w := func(used float64) Window {
		return Window{Name: "weekly", UsedPercent: used, ResetsAt: now.Add(time.Hour), At: now}
	}
	cases := []struct {
		name  string
		ws    []Window
		model string
		want  Room
	}{
		{"nothing read", nil, "", RoomOpen},
		{"well under", []Window{w(10)}, "", RoomOpen},
		{"just under the soft threshold", []Window{w(89.9)}, "", RoomOpen},
		{"at the soft threshold", []Window{w(90)}, "", RoomAvoided},
		{"99% is full", []Window{w(99)}, "", RoomFull},
		{"at the hard threshold", []Window{w(98)}, "", RoomFull},
		{"one full window shuts the rest", []Window{w(5), w(98.5)}, "", RoomFull},
		{"a window that has reset does not count", []Window{{Name: "weekly", UsedPercent: 100, ResetsAt: now.Add(-time.Minute), At: now.Add(-time.Hour)}}, "", RoomOpen},
		{"a model window counts for its model", []Window{{Name: "opus", UsedPercent: 99, ResetsAt: now.Add(time.Hour), Model: "opus"}}, "claude-opus-example", RoomFull},
		{"a model window does not count for another model", []Window{{Name: "opus", UsedPercent: 99, ResetsAt: now.Add(time.Hour), Model: "opus"}}, "claude-sonnet-example", RoomOpen},
	}
	for _, c := range cases {
		if got := RoomOf(c.ws, set, c.model, now); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
		s := Subscription{ID: "example", Windows: c.ws}
		if got := Room(levelOf(s, set, Request{Model: c.model, Now: now}, false)); got != c.want {
			t.Errorf("%s: the router's own level %v, want %v", c.name, got, c.want)
		}
	}
}

func TestNextIsWhereTheRouterPlacesNewWork(t *testing.T) {
	now := time.Date(2030, 1, 7, 12, 0, 0, 0, time.UTC)
	set := Defaults()
	sub := func(id string, used float64) Subscription {
		return Subscription{ID: id, ReadAt: now, Windows: []Window{{Name: "weekly", UsedPercent: used, ResetsAt: now.Add(time.Hour), At: now}}}
	}
	held := sub("b", 10)
	held.HoldUntil = now.Add(time.Hour)
	cases := []struct {
		name    string
		order   []Subscription
		exclude []string
		want    string
		rooms   []Room
	}{
		{"99% is passed over", []Subscription{sub("a", 10), sub("b", 99), sub("c", 10)}, []string{"a"}, "c", []Room{RoomOpen, RoomFull, RoomOpen}},
		{"past the soft threshold is avoided while another has room", []Subscription{sub("a", 10), sub("b", 92), sub("c", 10)}, []string{"a"}, "c", []Room{RoomOpen, RoomAvoided, RoomOpen}},
		{"only avoided accounts left", []Subscription{sub("a", 10), sub("b", 92)}, []string{"a"}, "b", []Room{RoomOpen, RoomAvoided}},
		{"a held subscription is paused", []Subscription{sub("a", 10), held, sub("c", 10)}, []string{"a"}, "c", []Room{RoomOpen, RoomPaused, RoomOpen}},
		{"nowhere to go", []Subscription{sub("a", 10), sub("b", 99)}, []string{"a"}, "", []Room{RoomOpen, RoomFull}},
		{"an unread subscription after a read one with room", []Subscription{sub("a", 10), {ID: "b"}, sub("c", 10)}, []string{"a"}, "c", []Room{RoomOpen, RoomUnread, RoomOpen}},
	}
	for _, c := range cases {
		st := State{Order: c.order}
		if got := Next(st, set, c.exclude, now); got.Subscription != c.want {
			t.Errorf("%s: next %q, want %q", c.name, got.Subscription, c.want)
		}
		for i, s := range c.order {
			if got := SubscriptionRoom(s, set, now); got != c.rooms[i] {
				t.Errorf("%s: %s room %v, want %v", c.name, s.ID, got, c.rooms[i])
			}
		}
	}
	model := sub("m", 10)
	model.Windows = append(model.Windows, Window{Name: "opus", UsedPercent: 95, ResetsAt: now.Add(time.Hour), At: now, Model: "opus"})
	if !ModelDependent(model, set, now) || ModelDependent(sub("x", 95), set, now) {
		t.Fatal("model dependence")
	}
}
