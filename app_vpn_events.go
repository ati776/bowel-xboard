package main

import "sync"

// vpnEventQueue handles Android VPN events one at a time, in the order the
// system sent them. The system callback only appends; the worker runs the
// app's handler, so fast on/off taps cannot overtake each other.
type vpnEventQueue struct {
	mu    sync.Mutex
	cond  *sync.Cond
	items []string
}

func newVPNEventQueue(handle func(string)) *vpnEventQueue {
	q := &vpnEventQueue{}
	q.cond = sync.NewCond(&q.mu)
	go func() {
		for {
			q.mu.Lock()
			for len(q.items) == 0 {
				q.cond.Wait()
			}
			ev := q.items[0]
			q.items = q.items[1:]
			if len(q.items) == 0 {
				q.items = nil
			}
			q.mu.Unlock()
			handle(ev)
		}
	}()
	return q
}

// Push queues an event and wakes the worker.
func (q *vpnEventQueue) Push(ev string) {
	q.mu.Lock()
	q.items = append(q.items, ev)
	q.mu.Unlock()
	q.cond.Signal()
}
