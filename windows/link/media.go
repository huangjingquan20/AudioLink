package link

import (
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"

	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

var badPath = errors.New("ICE 路径不符合已确认的手机 IPv4 / UDP，已停止")
var iceFailed = errors.New("P2P 连接中断")
var timeout = errors.New("UDP 打洞超时，请检查 STUN、直连规则和两端 NAT")

func peer(cfg Config, routes *paths) (*webrtc.PeerConnection, *webrtc.TrackLocalStaticRTP, *webrtc.RTPSender, error) {
	setting := webrtc.SettingEngine{}
	setting.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	setting.SetRemoteIPFilter(routes.accept)
	engine := &webrtc.MediaEngine{}
	fec := 0
	if cfg.FEC {
		fec = 1
	}
	codec := webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2, SDPFmtpLine: fmt.Sprintf("minptime=10;useinbandfec=%d;stereo=1;sprop-stereo=1", fec)}
	if err := engine.RegisterCodec(webrtc.RTPCodecParameters{RTPCodecCapability: codec, PayloadType: 111}, webrtc.RTPCodecTypeAudio); err != nil {
		return nil, nil, nil, err
	}
	api := webrtc.NewAPI(webrtc.WithSettingEngine(setting), webrtc.WithMediaEngine(engine))
	conf := webrtc.Configuration{}
	if cfg.STUN != "" {
		conf.ICEServers = []webrtc.ICEServer{{URLs: []string{cfg.STUN}}}
	}
	pc, err := api.NewPeerConnection(conf)
	if err != nil {
		return nil, nil, nil, err
	}
	track, err := webrtc.NewTrackLocalStaticRTP(codec, "audio", "audiolink")
	if err != nil {
		pc.Close()
		return nil, nil, nil, err
	}
	tr, err := pc.AddTransceiverFromTrack(track, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionSendonly})
	if err != nil {
		pc.Close()
		return nil, nil, nil, err
	}
	return pc, track, tr.Sender(), nil
}
func connect(ctx context.Context, w *websocket.Conn, cfg Config, st *Status, id identity, priv *ecdsa.PrivateKey, pub *ecdsa.PublicKey, nonce string, replies <-chan response) error {
	routes := &paths{public: id.IP}
	pc, track, sender, err := peer(cfg, routes)
	if err != nil {
		return err
	}
	defer pc.Close()
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		return err
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err = pc.SetLocalDescription(offer); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-gathered:
	case <-time.After(18 * time.Second):
		return timeout
	}
	challenge := randomID()
	o, err := sign(priv, id.Room, "offer", description{Nonce: nonce, Challenge: challenge, SDP: pc.LocalDescription().SDP})
	if err != nil {
		return err
	}
	deadline, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	if wsjson.Write(deadline, w, o) != nil {
		return errors.New("发送 SDP 失败")
	}
	st.State = "等待手机应答"
	cfg.Status(*st)
	var m envelope
	select {
	case r := <-replies:
		if r.err != nil {
			return r.err
		}
		m = r.message
	case <-deadline.Done():
		return errors.New("等待手机应答超时")
	}
	var answer description
	if !m.valid(pub, id.Room, "answer") || m.decode(&answer) != nil || answer.Challenge != challenge {
		return invalid
	}
	if err = checkAnswer(answer.SDP, cfg.Bitrate); err != nil {
		return err
	}
	shared := routes.configure(pc.LocalDescription().SDP, answer.SDP, tetherGateways())
	if pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer.SDP}) != nil {
		return errors.New("SDP 协商失败")
	}
	err = pump(ctx, w, cfg, st, routes, pc, sender, track)
	if shared && (err == timeout || err == iceFailed) && st.Since.IsZero() {
		if routes.hotspot.Load() == nil {
			return errors.New("两端公网 IP 相同，未发现手机热点地址。请更新两端或切换独立网络")
		}
		return errors.New("热点直连失败，请检查热点隔离或切换独立网络")
	}
	return err
}

func checkAnswer(s string, bitrate int) error {
	stereo, opus := false, false
	for line := range strings.SplitSeq(strings.ToLower(s), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "a=candidate:") && strings.Contains(line, " typ relay") {
			return badPath
		}
		if line == "a=rtpmap:111 opus/48000/2" {
			opus = true
		}
		if strings.HasPrefix(line, "a=fmtp:111 ") {
			for _, param := range strings.Split(strings.TrimPrefix(line, "a=fmtp:111 "), ";") {
				param = strings.TrimSpace(param)
				if param == "stereo=1" {
					stereo = true
				}
				var limit int
				if _, err := fmt.Sscanf(param, "maxaveragebitrate=%d", &limit); err == nil && limit < bitrate {
					return errors.New("手机允许的码率较低，请降低音质")
				}
			}
		}
	}
	if !stereo || !opus {
		return errors.New("未协商到 Opus 48 kHz 双声道")
	}
	return nil
}
func allowed(p *webrtc.ICECandidatePair, ip string) bool {
	return p != nil && p.Remote != nil && p.Local != nil && p.Remote.Address == ip && p.Remote.Protocol == webrtc.ICEProtocolUDP && p.Local.Typ != webrtc.ICECandidateTypeRelay && p.Remote.Typ != webrtc.ICECandidateTypeRelay
}
func pump(parent context.Context, w *websocket.Conn, cfg Config, st *Status, routes *paths, pc *webrtc.PeerConnection, sender *webrtc.RTPSender, track *webrtc.TrackLocalStaticRTP) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	closed := w.CloseRead(ctx)
	transport := sender.Transport().ICETransport()
	var sent atomic.Uint64
	var loss, jitter atomic.Uint32
	var reported atomic.Bool
	go func() {
		for {
			packets, _, err := sender.ReadRTCP()
			if err != nil {
				return
			}
			for _, p := range packets {
				if rr, ok := p.(*rtcp.ReceiverReport); ok && len(rr.Reports) > 0 {
					loss.Store(uint32(rr.Reports[0].FractionLost))
					jitter.Store(rr.Reports[0].Jitter)
					reported.Store(true)
				}
			}
		}
	}()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	start := time.Now()
	last := start
	var prev uint64
	var done chan error
	defer func() {
		cancel()
		if done != nil {
			<-done
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-closed.Done():
			return errors.New("信令或手机离线")
		case err := <-done:
			done = nil
			if err == nil {
				return errors.New("音频采集已结束")
			}
			return err
		case now := <-ticker.C:
			st.ICE = pc.ICEConnectionState().String()
			if pc.ConnectionState() != webrtc.PeerConnectionStateConnected {
				if done != nil || pc.ConnectionState() == webrtc.PeerConnectionStateFailed {
					return iceFailed
				}
				if now.Sub(start) > 25*time.Second {
					return timeout
				}
				st.State = "正在进行 UDP 打洞"
				cfg.Status(*st)
				continue
			}
			pair, err := transport.GetSelectedCandidatePair()
			if err != nil || !routes.allows(pair) {
				return badPath
			}
			st.Pair = fmt.Sprintf("%s → %s %s:%d UDP", pair.Local.Typ, pair.Remote.Typ, pair.Remote.Address, pair.Remote.Port)
			if done == nil {
				st.State = "发送中 · 底层路径未经验证"
				if pair.Remote.Address != routes.public {
					st.State = "发送中 · 手机共享网络 · 本地 UDP"
				}
				st.Since = now
				cfg.Status(*st)
				last = now
				done = make(chan error, 1)
				go func(result chan<- error) {
					var seed [6]byte
					rand.Read(seed[:])
					seq, ts := binary.BigEndian.Uint16(seed[:]), binary.BigEndian.Uint32(seed[2:])
					marker := true
					result <- cfg.Stream(ctx, func(frame []byte, d time.Duration) error {
						if ctx.Err() != nil {
							return ctx.Err()
						}
						stamp := ts
						ts += uint32(d * 48000 / time.Second)
						if len(frame) == 0 {
							marker = true
							return nil
						}
						path, e := transport.GetSelectedCandidatePair()
						if e != nil || !routes.allows(path) {
							return badPath
						}
						err := track.WriteRTP(&rtp.Packet{Header: rtp.Header{Version: 2, Marker: marker, SequenceNumber: seq, Timestamp: stamp}, Payload: frame})
						seq++
						marker = false
						sent.Add(uint64(len(frame)))
						return err
					})
				}(done)
			}
			if now.Sub(last) >= time.Second {
				total := sent.Load()
				st.Kbps = float64(total-prev) * 0.008 / now.Sub(last).Seconds()
				last = now
				prev = total
				st.HasRTCP = reported.Load()
				st.Loss = float64(loss.Load()) * 100 / 256
				st.Jitter = float64(jitter.Load()) / 48
				if stats, ok := transport.GetSelectedCandidatePairStats(); ok {
					st.RTT = stats.CurrentRoundTripTime * 1000
					st.Sent = stats.BytesSent
					st.Received = stats.BytesReceived
				}
				cfg.Status(*st)
			}
		}
	}
}
