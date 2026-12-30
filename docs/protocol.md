# AudioLink v0.1 信令

所有文本均为 UTF-8。地址示例为 `wss://audio.example.com:18443/ws` 和 `stun:198.51.100.8:3478`。设备检查 WSS 系统信任链和主机名。服务器不保存账号或房间。初始配对码是 JSON，含 url、stun、key（电脑 P-256 公钥的 X.509 SPKI DER 标准 Base64）、room（16 随机字节的小写十六进制）、expires（Unix 秒，5 分钟）。手机只能从可信的电脑屏幕或保密渠道获得该码。

1. 两端各发一次 `{"type":"join","role":"pc","room":"…"}` 或 role 为 phone 的消息。最大 512 字节。服务器回复 joined 和观测到的 ip，双方都在时发送 ready。每个角色只有一个席位。left 表示离线，error 表示拒绝。使用 WebSocket Ping/Pong 保活。
2. 后续每条消息最多 65536 字节。外层仅有 type、data 和 sig。data 是内层 JSON 的标准带填充 Base64。签名输入为 `type + LF + room + LF + data`，末尾无换行。使用 ECDSA P-256 和 SHA-256，sig 是 ASN.1 DER 签名的标准 Base64。验证原始 data 字符串，不重新序列化。服务检查结构、顺序和会话字段，公钥信任由两端建立。
3. 手机 hello 包含 key、name、nonce（16 随机字节的小写十六进制）、ip（STUN IPv4）。电脑验证签名。首次确认时用户比对两端显示的手机 SPKI 的 SHA-256 前 8 字节，之后固定完整公钥。拒绝未知密钥。IP 变化独立要求人工确认。
4. 电脑 offer 含 nonce、challenge（独立 16 字节随机量，同格式）、sdp。手机验证配对码绑定的电脑公钥签名、nonce 及配对有效性，再用手机密钥签名 answer，包含 challenge 和 sdp。电脑验证固定手机公钥和挑战值后才接受 SDP。两端均在 ICE 收集完成后发送完整 SDP。签名覆盖 DTLS 指纹及 ICE 参数。重连重新协商。
5. 只允许 UDP IPv4 和 Opus。电脑要求 PT 111、48000 Hz、双声道、stereo=1。检查可选的 maxaveragebitrate。拒绝 relay，发送前检查选中远端与已确认 IP 一致。v0.1.2 增加热点例外，仅当电脑 STUN 候选与已确认公网 IP 一致，且手机签名应答提供了与电脑当前 Wi-Fi 同子网私有网关完全匹配的 UDP host 候选时，允许该网关的 host 到 host 路径。此例外只在当前会话有效。连接失败或信令断开后停止，重试仍只允许 P2P。

服务器可见设备名、IP、SDP 和公钥，可拒绝服务。知道房间号的人可能抢占席位。旧 hello 可触发握手，旧 answer 无法通过新挑战。请认真核对首次指纹，勿共享二维码。Windows 使用当前用户 DPAPI，Android 使用 Android Keystore。解除配对时应在两端都清除授权，重新生成身份和房间。
