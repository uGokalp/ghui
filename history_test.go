package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestSwipeKeepsItsGestureFromScrolling(t *testing.T) {
	a, _ := testApp(t, KindIssues)
	at := time.Unix(0, 0)
	scroll := func(ev ui.ScrollEvent) bool {
		at = at.Add(10 * time.Millisecond)
		ev.Precise = true
		return a.swipeAt(ev, at)
	}

	if scroll(ui.ScrollEvent{DX: 12, Began: true}) != true {
		t.Fatal("a sideways start was left to scroll")
	}
	if scroll(ui.ScrollEvent{DX: 6, DY: 9}) != true {
		t.Fatal("a swipe's drift up or down scrolled the page")
	}
	if scroll(ui.ScrollEvent{Ended: true}) != true {
		t.Fatal("a swipe's end was left to scroll")
	}
	if scroll(ui.ScrollEvent{DY: 14, Momentum: true}) != true {
		t.Fatal("a swipe's momentum scrolled the page")
	}

	if scroll(ui.ScrollEvent{DY: 12, Began: true}) != false {
		t.Fatal("a scroll was taken as a swipe")
	}
	if scroll(ui.ScrollEvent{DX: 20}) != false {
		t.Fatal("a scroll turned into a swipe")
	}

	a.pal.open = true
	if scroll(ui.ScrollEvent{DX: 12, Began: true}) != false {
		t.Fatal("a swipe was taken while typing")
	}
}

func TestSwipeLeavesWhatTheContentScrollsWith(t *testing.T) {
	a, _ := testApp(t, KindPRs)
	at := time.Unix(0, 0)
	scroll := func(ev ui.ScrollEvent) bool {
		at = at.Add(10 * time.Millisecond)
		ev.Precise = true
		return a.swipeAt(ev, at)
	}

	if scroll(ui.ScrollEvent{DX: 12, DY: 2, Began: true, Taken: true}) {
		t.Fatal("a diagonal scroll the diff took was taken as a swipe")
	}
	if scroll(ui.ScrollEvent{DX: 90}) {
		t.Fatal("a scroll the content began turned into a swipe as it ran out")
	}
	if scroll(ui.ScrollEvent{DX: 12, Began: true}) != true {
		t.Fatal("a sideways scroll the content left was not a swipe")
	}
}
