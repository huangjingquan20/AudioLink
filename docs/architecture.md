# 架构和信任边界

```text
浏览器、游戏 → 系统混音 → WASAPI loopback → 48 kHz / 双声道
                                    ↓ 20 ms
                              libopus → Pion
                                      │ DTLS-SRTP / UDP4
                            Windows 默认网络与现有 TUN
                                      ↓
                  手机 WebRTC → AudioTrack → 系统媒体输出

电脑 ←──── WSS / SDP ────→ VPS ←──── WSS / SDP ────→ 手机
电脑 ──── STUN Binding ──→ VPS ←──── STUN Binding ─── 手机
```

- `windows/audio` 负责采集、转换和编码。桌面层以 Win32 托盘和 WebView2 提供设置，`windows/link` 负责身份、会话、RTP 序列和 RTCP 反馈。无连接时不启动采集。静音略过的帧只推进 RTP 时间戳。
- `android/app` 使用原生视图、媒体前台服务、WebRTC 接收与系统媒体音频焦点。无需手机录音或 VPN。蓝牙路由和额外延迟取决于系统。
- `server` 仅提供限长 WSS 会话和 STUN Binding。没有 TURN 监听、媒体端点或音频缓存。Pion 的依赖树包含 TURN 协议库，产品配置只接受 STUN 地址。应用不接管物理网卡或修改系统路由。
- 采用原生 Win32 宿主和内嵌 HTML 以免额外安装 Node 工具链。Windows 仍需要 WebView2 Runtime 和随包的 Opus DLL。

96 kbps 恒定净载荷每小时约 43.2 MB，每天 8 小时连续 30 天约 10.37 GB。可变码率、静音、FEC、UDP/SRTP 头和控制流量都会影响结果。ICE 统计没有包含全部线路开销，计费请以运营商为准。
