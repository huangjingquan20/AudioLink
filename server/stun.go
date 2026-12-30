package main

import (
	"net"
	"net/netip"
	"time"

	"github.com/pion/stun/v3"
)

func serveSTUN(c *net.UDPConn) error {
	// Read a complete UDP datagram even on platforms where truncation fails.
	var buf [65535]byte
	var limit limiter
	for {
		n, src, err := c.ReadFromUDPAddrPort(buf[:])
		if err != nil {
			return err
		}
		if n > 1500 || !limit.allow(src.Addr(), 32, 256, time.Second) {
			continue
		}
		if resp := binding(buf[:n], src); resp != nil {
			// A send error affects only this transaction.
			_, _ = c.WriteToUDPAddrPort(resp, src)
		}
	}
}

// Never send to an address provided in the payload. No TURN allocation,
// alternate reply address, credential service or forwarding path exists.
func binding(raw []byte, src netip.AddrPort) []byte {
	if !src.Addr().Is4() || src.Port() == 0 || !stun.IsMessage(raw) || len(raw)%4 != 0 {
		return nil
	}
	req := &stun.Message{Raw: raw}
	if req.Decode() != nil || req.Type != stun.BindingRequest || int(req.Length)+20 != len(raw) {
		return nil
	}
	if req.Contains(stun.AttrFingerprint) && stun.Fingerprint.Check(req) != nil {
		return nil
	}
	for _, attr := range req.Attributes {
		if attr.Type < 0x8000 {
			return nil
		} // no mandatory extensions supported
	}
	mapped := &stun.XORMappedAddress{IP: src.Addr().AsSlice(), Port: int(src.Port())}
	res, err := stun.Build(stun.BindingSuccess, stun.NewTransactionIDSetter(req.TransactionID), mapped, stun.Fingerprint)
	if err != nil {
		return nil
	}
	return res.Raw
}
