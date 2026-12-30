package link

import (
	"github.com/pion/webrtc/v4"
	"net"
	"testing"
)

func TestHotspotGate(t *testing.T) {
	const public = "203.0.113.5"
	const gateway = "192.168.43.1"
	const offer = "a=candidate:1 1 udp 1 203.0.113.5 9000 typ srflx\r\n"
	const answer = "a=candidate:2 1 UDP 1 192.168.43.1 9010 typ host\r\n"
	for _, c := range []struct {
		local, remote, gw string
		ok                bool
	}{
		{offer, answer, gateway, true}, {"", answer, gateway, false}, {offer, answer, "192.168.43.2", false}, {offer, "", gateway, false}, {offer, "a=candidate:1 1 tcp 1 192.168.43.1 9010 typ host", gateway, false},
	} {
		p := &paths{public: public}
		p.configure(c.local, c.remote, []string{c.gw})
		pair := &webrtc.ICECandidatePair{Local: &webrtc.ICECandidate{Typ: webrtc.ICECandidateTypeHost}, Remote: &webrtc.ICECandidate{Typ: webrtc.ICECandidateTypeHost, Protocol: webrtc.ICEProtocolUDP, Address: gateway}}
		if !p.accept(net.ParseIP(public)) || p.accept(net.ParseIP(gateway)) != c.ok || p.allows(pair) != c.ok || p.accept(net.ParseIP("192.168.43.3")) {
			t.Fatal(c)
		}
		pair.Remote.Typ = webrtc.ICECandidateTypeRelay
		if p.allows(pair) {
			t.Fatal("relay")
		}
	}
}
