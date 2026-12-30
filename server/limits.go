package main

import (
	"net/netip"
	"sync"
	"time"
)

// Each listener uses a separate small, bounded window. Count all attempts,
// including malformed packets, before decoding any payload.
type limiter struct {
	mu       sync.Mutex
	reset    time.Time
	attempts map[netip.Addr]int
	total    int
}

func (l *limiter) allow(ip netip.Addr, perIP, global int, window time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if !now.Before(l.reset) {
		l.reset = now.Add(window)
		l.attempts = make(map[netip.Addr]int)
		l.total = 0
	}
	if l.total >= global || l.attempts[ip] >= perIP {
		return false
	}
	l.total++
	l.attempts[ip]++
	return true
}
