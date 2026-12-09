package main

import "testing"

func TestEmptyListSaysSoAcrossIt(t *testing.T) {
	a, _ := testApp(t, KindIssues)
	a.issues, a.loading = nil, false
	tt := newTester(a.ws.view, 1100, 600)
	tt.Frame()
	if r, ok := tt.Find("No open issues"); !ok || r.W < 100 {
		t.Fatalf("the empty list's title is %+v", r)
	}
}
