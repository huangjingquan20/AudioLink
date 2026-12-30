# AudioLink

将 Windows 的系统声音实时发送到自己的 Android 手机，在手机上用蓝牙耳机收听。电脑和手机可以位于不同网络。需要一台有公网 IPv4 和可信 TLS 证书的 VPS 帮助配对和打洞。

**v0.1.2 是测试版。** 本地双端 WebRTC、信令、Windows 采集及三端构建已验证。实际移动网络、TUN 路径、蓝牙与锁屏效果仍需真机验收。详见[测试报告](docs/testing.md)。

**手机热点测试**　电脑连接接收手机的 Wi-Fi 热点时，请将两端都更新至 v0.1.2。保留原配对，在手机点击「连接」，电脑点击「开始发送」。若两端公网 IP 相同，客户端会尝试使用手机签名应答中与电脑 Wi-Fi 网关匹配的地址。部分系统可能不公开热点接口或限制本地通信，此时可让电脑接入独立宽带后重试。

## 下载

从 [GitHub 预发布页](https://github.com/huangjingquan20/AudioLink/releases/tag/v0.1.2) 下载并核对 SHA256SUMS。

| 文件 | 用途 |
|---|---|
| AudioLink-windows-x64.zip | Windows 10/11 x64。解压后运行 AudioLink.exe，保留 DLL。依赖 WebView2，未做 Authenticode 签名。 |
| AudioLink.apk | Android 8.0+ 通用测试包，使用调试签名。长期使用请自行签署正式版。 |
| audiolink-server-linux-amd64.tar.gz | Debian 12 x86_64 服务端，含 systemd、预检和安装脚本。 |

## 第一次收听

1. [部署服务端](docs/deployment.md)。先检查端口、证书和防火墙，默认只需要 TCP 18443 和 UDP 3478。验证 HTTPS 健康检查。
2. 按[直连指南](docs/v2rayn-direct.md)在接管 TUN 的路由层添加 STUN 服务器单一 IPv4 和 UDP 端口的 direct 规则。程序不会修改代理、路由表或防火墙。
3. 在 [Windows 发送端](docs/windows.md)填写 `wss://audio.example.com:18443/ws` 和 `stun:198.51.100.8:3478`，替换示例域名和地址。生成二维码。
4. 在 [Android 接收端](docs/android.md)先连耳机并调低音量，再用移动网络扫码或导入完整配对码。只在电脑和手机指纹一致时授权。把手机 STUN 公网 IPv4 的 UDP /32 加入直连规则，然后在电脑上确认。
5. 播放一段非隐私声音。查看候选地址、流量和丢包，核对代理日志及物理网卡。**即使没有 TURN，也不能仅凭 ICE 成功判断 TUN 内部使用了直连。** 若 IP 改变，请先更新规则再确认。

默认 Opus 96 kbps，48 kHz 双声道，每帧 20 ms。支持 32、48、64、96、128、192 kbps。电脑端暂停会停止采集。手机端暂停仅停止本地播放，节省流量请断开。共享模式下其他应用的通知声也可能被采集。

服务只提供 WSS 信令和 STUN。客户端不使用 TURN，不通过 VPS 上传音频。运营商 NAT 或防火墙可能让 P2P 无法建立。连接失败时没有中继兜底。仅支持一台电脑绑定一台手机，媒体仅使用 IPv4 UDP。

## 从源码构建

Windows x64、PowerShell、Go 1.27.4、JDK 17 和 Android SDK 35。首次构建需下载依赖。详见各端文档中的工具版本与签名步骤。

```powershell
./scripts/build-server.ps1
./scripts/build-windows.ps1
./scripts/build-android.ps1
```

生成物分别放在 `dist/server`、`dist/windows`、`dist/android`。Git 不跟踪这些目录。请勿提交任何设备文件、配对码、真实服务配置或签名密钥。

[架构](docs/architecture.md) · [信令与认证](docs/protocol.md) · [故障排查](docs/troubleshooting.md) · [开发进度](docs/progress.md) · [第三方声明](THIRD_PARTY_NOTICES.md)
