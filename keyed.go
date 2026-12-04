package main

// repeat tells apart equal values in one list, so each has a key of its own.
type repeat[T comparable] struct {
	value T
	n     int
}

func uniqueKeys[T comparable](values []T) []repeat[T] {
	seen := make(map[T]int, len(values))
	keys := make([]repeat[T], len(values))
	for i, v := range values {
		keys[i] = repeat[T]{v, seen[v]}
		seen[v]++
	}
	return keys
}
