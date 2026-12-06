package main

import (
	"errors"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
)

// Lowering scrutiny is a person's alone, whoever else may change the level;
// raising it, or keeping it, is open to the loop's owner as well. A plausible
// wrong rule (the owner may do anything) fails the first row.
func TestDecideReviewLevelChange(t *testing.T) {
	notOwner := errors.New("not the owner")
	for _, c := range []struct {
		name string
		c    reviewLevelChange
		ok   bool
	}{
		{"owner lowers standard to light", reviewLevelChange{From: control.ReviewStandard, To: control.ReviewLight}, false},
		{"owner lowers thorough to standard (clear)", reviewLevelChange{From: control.ReviewThorough, To: control.ReviewStandard}, false},
		{"owner raises standard to thorough", reviewLevelChange{From: control.ReviewStandard, To: control.ReviewThorough}, true},
		{"owner raises light to standard", reviewLevelChange{From: control.ReviewLight, To: control.ReviewStandard}, true},
		{"owner keeps light", reviewLevelChange{From: control.ReviewLight, To: control.ReviewLight}, true},
		{"other thread raises", reviewLevelChange{From: control.ReviewLight, To: control.ReviewThorough, Caller: notOwner}, false},
		{"other thread lowers", reviewLevelChange{From: control.ReviewThorough, To: control.ReviewLight, Caller: notOwner}, false},
		{"person lowers", reviewLevelChange{From: control.ReviewThorough, To: control.ReviewLight, Person: true}, true},
		{"person raises", reviewLevelChange{From: control.ReviewLight, To: control.ReviewThorough, Person: true}, true},
	} {
		err := decideReviewLevelChange(c.c)
		if (err == nil) != c.ok {
			t.Errorf("%s: err %v, want ok %v", c.name, err, c.ok)
		}
		if control.ReviewLevelLowers(c.c.From, c.c.To) && !c.c.Person && !errors.Is(err, errReviewLevelLowerNotPerson) {
			t.Errorf("%s: lowering refused for the wrong reason: %v", c.name, err)
		}
	}
}

func TestReviewLevelProjectedToPanel(t *testing.T) {
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, c := range []struct {
		view reviewLevelView
		want string
	}{
		{reviewLevelView{Level: "standard"}, ""},
		{reviewLevelView{Level: "light", Set: true, By: "person", SetAt: &at}, "light"},
		{reviewLevelView{Level: "standard", Set: true, By: "person", SetAt: &at}, "standard"},
		{reviewLevelView{Level: "standard", Unreadable: true}, "standard"},
	} {
		v := c.view
		l, _ := projectDockLoop(dockInput{Status: &statusOut{ReviewLevel: &v}}, at, time.Minute, false)
		if l.ReviewLevel != c.want {
			t.Errorf("%+v: panel level %q, want %q", c.view, l.ReviewLevel, c.want)
		}
	}
	if l, _ := projectDockLoop(dockInput{}, at, time.Minute, false); l.ReviewLevel != "" {
		t.Errorf("no status: %q", l.ReviewLevel)
	}
}
