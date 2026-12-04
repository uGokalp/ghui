package main

import "context"

// A readSlot holds one kind of read in a tab. Beginning a read, or
// cancelling, makes every older token stale and cancels its context, so
// its results are dropped. Only the main thread touches it.
type readSlot struct {
	generation int
	stopRead   context.CancelFunc
}

// A readToken stands for one read begun in a slot. A read that streams may
// post any number of results with it.
type readToken struct {
	generation int
	ctx        context.Context
}

func (s *readSlot) begin() readToken {
	s.cancel()
	ctx, stopRead := context.WithCancel(context.Background())
	s.stopRead = stopRead
	return readToken{generation: s.generation, ctx: ctx}
}

func (s *readSlot) accepts(t readToken) bool {
	return t.generation != 0 && t.generation == s.generation
}

func (s *readSlot) cancel() {
	if s.stopRead != nil {
		s.stopRead()
		s.stopRead = nil
	}
	s.generation++
}

// tabReads are a tab's read slots.
type tabReads struct {
	list, detail, prefetch, prefetchDiff, diff, reference, mergeInfo, ciCounts, openCounts readSlot
}

func (r *tabReads) cancel() {
	for _, s := range []*readSlot{&r.list, &r.detail, &r.prefetch, &r.prefetchDiff, &r.diff, &r.reference, &r.mergeInfo, &r.ciCounts, &r.openCounts} {
		s.cancel()
	}
}
