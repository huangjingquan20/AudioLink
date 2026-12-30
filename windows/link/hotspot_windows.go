package link

import (
	"net"
	"strings"
	"sync/atomic"
	"unsafe"

	"github.com/pion/webrtc/v4"
	"golang.org/x/sys/windows"
)

// Only consider a private, on-link IPv4 gateway of an active Wi-Fi or RNDIS adapter.
func tetherGateways() []string {
	size := uint32(15000)
	for size <= 1<<20 {
		buf := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_INET, windows.GAA_FLAG_INCLUDE_GATEWAYS, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW && size > uint32(len(buf)) {
			continue
		}
		if err != nil {
			return nil
		}
		var result []string
		for a := first; a != nil; a = a.Next {
			if a.OperStatus != windows.IfOperStatusUp {
				continue
			}
			description := strings.ToLower(windows.UTF16PtrToString(a.Description))
			if a.IfType != windows.IF_TYPE_IEEE80211 && !strings.Contains(description, "remote ndis") && !strings.Contains(description, "rndis") {
				continue
			}
			for g := a.FirstGatewayAddress; g != nil; g = g.Next {
				ip := g.Address.IP().To4()
				if !ip.IsPrivate() {
					continue
				}
				for u := a.FirstUnicastAddress; u != nil; u = u.Next {
					local := u.Address.IP().To4()
					mask := net.CIDRMask(int(u.OnLinkPrefixLength), 32)
					if local.IsPrivate() && len(mask) == 4 && u.OnLinkPrefixLength > 0 && !local.Equal(ip) && local.Mask(mask).Equal(ip.Mask(mask)) {
						result = append(result, ip.String())
						break
					}
				}
			}
		}
		return result
	}
	return nil
}

func hasCandidate(sdp, ip, kind string) bool {
	for line := range strings.SplitSeq(sdp, "\n") {
		if !strings.HasPrefix(line, "a=candidate:") {
			continue
		}
		f := strings.Fields(line)
		if len(f) >= 8 && f[1] == "1" && strings.EqualFold(f[2], "udp") && f[4] == ip && f[6] == "typ" && f[7] == kind {
			return true
		}
	}
	return false
}

// The ICE filter can run concurrently while the signed answer is being applied.
type paths struct {
	public  string
	hotspot atomic.Pointer[string]
}

func (p *paths) accept(addr net.IP) bool {
	h := p.hotspot.Load()
	return addr.String() == p.public || (h != nil && addr.String() == *h)
}
func (p *paths) allows(pair *webrtc.ICECandidatePair) bool {
	h := p.hotspot.Load()
	return allowed(pair, p.public) || (h != nil && allowed(pair, *h) && pair.Remote.Typ == webrtc.ICECandidateTypeHost && pair.Local.Typ == webrtc.ICECandidateTypeHost)
}
func (p *paths) configure(offer, answer string, gateways []string) bool {
	if !hasCandidate(offer, p.public, "srflx") {
		return false
	}
	for _, ip := range gateways {
		if hasCandidate(answer, ip, "host") {
			p.hotspot.Store(&ip)
			break
		}
	}
	return true
}
