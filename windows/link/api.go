// Package link authenticates the receiver and carries Opus over a UDP4 WebRTC session.
package link

import (
	"context"
	"time"
)

type Config struct {
	URL, STUN string
	Bitrate   int
	FEC       bool
	Confirm   func(name, fingerprint string) bool
	ConfirmIP func(ip, previous string) bool
	Stream    func(ctx context.Context, send func([]byte, time.Duration) error) error
	Status    func(Status)
}

type Status struct {
	HasRTCP                                          bool
	State, Phone, IP, ConfirmedIP, ICE, Pair, Signal string
	RTT, Jitter, Loss, Kbps                          float64
	Since                                            time.Time
	Sent, Received                                   uint64
}
