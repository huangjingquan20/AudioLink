# AudioLink

AudioLink 将 Windows 的系统声音实时发送到 Android 手机，可通过手机扬声器或蓝牙耳机收听。Windows 从所选播放设备采集音频，并使用 Opus 压缩。手机和电脑通过自建服务交换连接信息，音频通过 WebRTC 加密后点对点传输。

## 下载 v0.1.5

在 [GitHub Release](https://github.com/huangjingquan20/AudioLink/releases/tag/v0.1.5) 下载，使用同页的 `SHA256SUMS` 核对文件。

| 文件 | 用途 |
|---|---|
| `AudioLink-Setup-0.1.5-x64.exe` | Windows 当前用户安装包，含开始菜单入口和卸载程序 |
| `AudioLink-windows-x64.zip` | Windows 便携版，完整解压后运行 `AudioLink.exe` |
| `AudioLink.apk` | Android 0.1.5 测试版，使用调试签名 |
| `audiolink-server-linux-amd64.tar.gz` | Debian 12 x86_64 服务端，包含 systemd 部署脚本 |

## 功能

- 通过二维码或完整配对码绑定手机，电脑端核对设备指纹后授权。点击「配对新手机」可解除旧绑定并生成新码。
- 支持开始、暂停、停止发送和完全退出。关闭 Windows 主窗口会退出，最小化可驻留托盘。蓝牙耳机断开后，Android 按系统媒体输出路由继续播放。
- 支持 48 kHz 双声道、32–192 kbps、静音节流和可选带内纠错。首次安装默认 48 kbps、20 ms 帧。10 ms 模式减少编码等待，并提高发包频率。
- 显示编码速率、往返时间、丢包和流量。手机另显示抖动缓冲。

## 环境要求和限制

- **电脑**需要 Windows 10/11 x64 和 Microsoft Edge WebView2 Runtime。Windows 安装包及便携版未做 Authenticode 签名。
- **手机**需要 Android 8.0 或以上。安装测试 APK 时需要允许对应来源安装应用。覆盖更新需使用同一签名。蓝牙设备和系统缓冲会增加实际听到的延迟。
- **服务端**需要可达的公网 IPv4、域名和可信 TLS 证书。默认端口是 TCP 18443（WSS）和 UDP 3478（STUN）。服务端提供信令和 STUN，音频直接在两端传输。
- **网络**仅支持 IPv4 UDP 音频，每台电脑绑定一台手机。服务没有 TURN 中继，部分运营商 NAT、防火墙、代理或 TUN 路由会使跨网连接失败。Wi-Fi 热点或 USB 共享网络（RNDIS）可尝试本地直连，具体取决于设备和接口。程序不会自动改系统路由。
- **流量**按音频内容和网络而变。48 kbps 恒定速率约为每小时 21.6 MB 音频载荷。电脑计 ICE 收发字节，手机计压缩音频载荷，两边都包含本地传输。运营商用量以账单为准。手机暂停仅停止本地播放，停止发送请在电脑点击「暂停」或「停止」。
- **采集范围**是所选播放设备的系统混音，可能包含通知声。当前版本为预发布版，已在 Windows 与 Android USB 共享网络上验证，其他网络和机型的表现取决于实际环境。

## 快速开始

1. 部署服务端并验证健康检查。[部署文档](docs/deployment.md)
2. 在 Windows 填写自己的 WSS 和 STUN 地址，例如 `wss://audio.example.com:18443/ws` 和 `stun:198.51.100.8:3478`。
3. 点击「配对新手机」，在 Android 扫描二维码，并在电脑核对指纹和确认手机地址。已有配对可让手机先点击「连接」，再在电脑点击「开始发送」。
4. 使用 TUN 时，根据实际路由配置 STUN 和手机公网 IPv4 的 UDP 直连，核对代理日志或网卡路径。[v2rayN 直连指南](docs/v2rayn-direct.md)

## 从源码构建

需要 PowerShell、Go 1.27.4、JDK 17 和 Android SDK 35。Windows 安装包使用 Inno Setup 6，先运行 Windows 构建，再用 `ISCC.exe` 编译 `deploy/AudioLink.iss`。

```powershell
./scripts/build-server.ps1
./scripts/build-windows.ps1
./scripts/build-android.ps1
```

产物位于 `dist/`。部署配置、设备身份、配对码和签名密钥应保存在本地。

[架构](docs/architecture.md) · [Windows](docs/windows.md) · [Android](docs/android.md) · [故障排查](docs/troubleshooting.md) · [第三方声明](THIRD_PARTY_NOTICES.md)
