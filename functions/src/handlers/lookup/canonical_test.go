package main

import "testing"

func TestCanonicalCacheKey(t *testing.T) {
	code, err := validateLocalCode("pHx")
	if err != nil || code != "PHX" {
		t.Fatalf("got %q, %v, want PHX", code, err)
	}
}
