# 开发进度

## v0.1.0

Windows 采集和编码位于 windows/audio，设备身份、WSS、Pion 和联合测试位于 windows/link。桌面状态与托盘逻辑在 windows 主包。Android 代码在 android/app/src/main/java/io/audiolink，分为界面、媒体服务、连接、身份、STUN 及 WebRTC。server 为独立的 Go 模块，部署脚本在 deploy。重新构建请在仓库根目录运行 README 的三个脚本。

已完成三端本机构建、自动化测试及打包。具体结果和实机任务见[验收表](testing.md)。没有改动生产 VPS、代理或系统路由。没有在仓库保存生产证书或签名密钥。

## 后续优先级

1. 在真实 Android 设备验证首次扫码、Keystore 签名与原生 WebRTC stereo SDP。首先用可控网络，再用移动网络。IPv4 可能因目的地址而变化，确认保护逻辑不会自动放宽限制。
2. 在有可信证书的测试 VPS 部署并检查 UDP 直连证据，完成两小时负载、蓝牙和断线恢复测试。
3. 根据测试结果调节 FEC、码率和播放缓冲，跟踪后台内存与 CPU。评估有明确独立路径验证的 IPv6 支持。当前不会自动切换 IPv6。
4. 正式分发前完成代码签名、独立安全复核和许可选择。不要将签名密钥保存在工程目录。
