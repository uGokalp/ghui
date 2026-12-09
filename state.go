package main

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The app keeps its state in plain fields, changed by handlers, posted
// results and timers. Each of them ends by moving revision, which every
// binding of a view reads: a view follows the state as a whole, and
// MyGo remakes or repaints only what came out different.
var revision = ui.NewSignal(0)

// changed tells the views the state changed. Handlers need not call it;
// work changing the state outside one, as tests draining their queue, does.
func changed() { revision.Set(revision.Peek() + 1) }

var following, quiet bool

// followHandlers has every handler of the windows tell the views.
func followHandlers() {
	if !following {
		following = true
		ui.AfterHandlers(func() {
			if quiet {
				quiet = false
				return
			}
			changed()
		})
	}
}

// unchanged tells that the handler running changed nothing a view shows,
// as a scroll the swipe let go by: the views are left as they are.
func unchanged() { quiet = true }

// track makes the binding or memo running follow the state.
func track() { revision.Get() }

// live is fn as a binding following the state.
func live[T any](fn func() T) func() T {
	return func() T {
		revision.Get()
		return fn()
	}
}

// liveIf is a condition following the state, for ui.Show and style.When.
func liveIf(fn func() bool) func() bool { return live(fn) }

// on makes what fn makes of key's value, anew as it changes: the parts of
// a view whose structure follows the state, keyed by what decides it.
func on[K comparable](key func() K, fn func(K)) {
	ui.DynamicOn(live(key), fn)
}

// when shows then while cond holds, else otherwise.
func when(cond func() bool, then func(), otherwise ...func()) {
	ui.Show(liveIf(cond), then, otherwise...)
}

// color is a color following the state.
func color(fn func() style.Color) func() style.Color { return live(fn) }

// eased animates the colors an element's style changes to.
var eased = ui.Animate(&ui.Transition{Animation: quick, Colors: true})

// place is where a list is scrolled and the item the keys are on (its
// key, 0 for none), kept by the
// app as the list's elements come and go: a list shown keeps it with
// keepPlace, and scrolling it scrolls that list, or the next shown.
type place struct {
	chosen  int
	top     int
	list    scroller
	pending func(scroller)
}

type scroller interface {
	ScrollTo(i int, align style.Alignment, a ...ui.Animation)
	ScrollToEnd()
	Visible() (first, last int)
	AtEnd() bool
}

func newPlace() *place { return &place{} }

func (p *place) do(fn func(scroller)) {
	if p.list != nil {
		fn(p.list)
		return
	}
	p.pending = fn
}

func (p *place) ScrollTo(i int, align style.Alignment) {
	p.top = i
	p.do(func(l scroller) { l.ScrollTo(i, align) })
}

func (p *place) ScrollToEnd() { p.do(scroller.ScrollToEnd) }

// AtEnd tells whether the list shown shows its end.
func (p *place) AtEnd() bool { return p.list != nil && p.list.AtEnd() }

// Visible is the rows shown, or from the top kept while no list shows.
func (p *place) Visible() (first, last int) {
	if p.list != nil {
		return p.list.Visible()
	}
	return p.top, p.top + 1
}

// keepPlace has list show and keep p, until the view making it goes.
func keepPlace(list scroller, p *place) {
	p.list = list
	if p.pending != nil {
		p.pending(list)
		p.pending = nil
	} else if p.top > 0 {
		list.ScrollTo(p.top, style.Start)
	}
	ui.OnCleanup(func() {
		if p.list == list {
			p.top, _ = list.Visible()
			p.list = nil
		}
	})
}

// drawn has el paint again as the state changes, for a Draw reading it,
// and as the animations given move.
func drawn(el ui.Element, moving ...*ui.Animated) ui.Element {
	ui.Effect(func() {
		track()
		for _, m := range moving {
			m.Get()
		}
		el.Repaint()
	})
	return el
}

// act runs fn, which changes the state outside a handler, as an effect
// answering a signal, and tells the views.
func act(fn func()) {
	fn()
	changed()
}

// bindText is a signal for a field editing *text: typing changes it, and
// it follows the app's changes of it.
func bindText(text *string) *ui.Signal[string] {
	sig := ui.NewSignal(*text)
	ui.Watch(sig.Get, func(v, _ string) {
		if *text != v {
			act(func() { *text = v })
		}
	})
	ui.Watch(live(func() string { return *text }), func(v, _ string) { sig.Set(v) })
	return sig
}

// bindBool is bindText for a switch or a checkbox.
func bindBool(get func() bool, set func(bool)) *ui.Signal[bool] {
	sig := ui.NewSignal(get())
	ui.Watch(sig.Get, func(v, _ bool) {
		if get() != v {
			act(func() { set(v) })
		}
	})
	ui.Watch(live(get), func(v, _ bool) { sig.Set(v) })
	return sig
}
