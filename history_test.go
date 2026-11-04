package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestSwipeKeepsItsGestureFromScrolling(t *testing.T) {
	a, _ := testApp(t, KindIssues)
	at := time.Unix(0, 0)
	scroll := func(ev ui.InputEvent) bool {
		at = at.Add(10 * time.Millisecond)
		ev.Kind, ev.Precise, ev.Time = ui.InputScroll, true, at
		return a.swipeInput(ev)
	}

	if scroll(ui.InputEvent{DX: 12, Began: true}) != true {
		t.Fatal("a sideways start was left to scroll")
	}
	if scroll(ui.InputEvent{DX: 6, DY: 9}) != true {
		t.Fatal("a swipe's drift up or down scrolled the page")
	}
	if scroll(ui.InputEvent{Ended: true}) != true {
		t.Fatal("a swipe's end was left to scroll")
	}
	if scroll(ui.InputEvent{DY: 14, Momentum: true}) != true {
		t.Fatal("a swipe's momentum scrolled the page")
	}

	if scroll(ui.InputEvent{DY: 12, Began: true}) != false {
		t.Fatal("a scroll was taken as a swipe")
	}
	if scroll(ui.InputEvent{DX: 20}) != false {
		t.Fatal("a scroll turned into a swipe")
	}

	a.typingNow = true
	if scroll(ui.InputEvent{DX: 12, Began: true}) != false {
		t.Fatal("a swipe was taken while typing")
	}
}
