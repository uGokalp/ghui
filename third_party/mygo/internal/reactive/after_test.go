package reactive

import "testing"

func TestAfterHandlersRunOncePerOutermostHandler(t *testing.T) {
	n := 0
	remove := AfterHandlers(func() { n++ })
	Handle(func() { Handle(func() {}) })
	Handle(func() {})
	remove()
	Handle(func() {})
	if n != 2 {
		t.Errorf("ran %d times", n)
	}
}
