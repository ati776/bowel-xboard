package main

import (
	"sync"
	"testing"
	"time"
)

func TestVPNEventQueueKeepsOrderAndRunsOneAtATime(t *testing.T) {
	var mu sync.Mutex
	var got []string
	active := 0
	overlap := false
	q := newVPNEventQueue(func(ev string) {
		mu.Lock()
		active++
		if active > 1 {
			overlap = true
		}
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		mu.Lock()
		got = append(got, ev)
		active--
		mu.Unlock()
	})
	for _, ev := range []string{"up", "down", "up", "down", "up"} {
		q.Push(ev)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n == 5 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("events handled = %d, want 5", n)
		}
		time.Sleep(2 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if overlap {
		t.Fatal("events were handled concurrently")
	}
	want := []string{"up", "down", "up", "down", "up"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event order = %v, want %v", got, want)
		}
	}
}
