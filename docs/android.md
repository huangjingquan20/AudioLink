# Android 接收端

v0.1.1 使用与 v0.1.0 相同的测试签名，已安装旧版测试包时可以直接覆盖安装。单元测试包含 Robolectric 界面测试，首次执行需要从 Maven Central 下载 Android 15 测试依赖。测试依赖不会打包进 APK。

支持 Android 8.0 及以上。通用 APK 含 arm64-v8a、armeabi-v7a、x86 和 x86_64 原生库。使用 Kotlin 和 Android 原生视图，媒体路径由 WebRTC JavaAudioDeviceModule 和 AudioTrack 提供。无麦克风权限，无广告或统计 SDK。

## 安装与首次连接

1. 将 `dist/android/AudioLink.apk` 传到手机，核对发布的 SHA-256 后本地安装。允许所用文件管理器“安装未知应用”后可再关闭。调试版仅供测试，请自签正式版本用于长期收听。
2. 在系统蓝牙设置连接耳机，确认已打开媒体音频并调低音量。应用使用系统默认媒体输出，**启动播放时如果未连接耳机，声音可能从扬声器播放**。
3. 在 Windows 创建新配对。手机点“扫码配对”并允许使用摄像头，或“输入配对码”粘贴完整 JSON。二维码在设备上识别。请勿把配对内容交给在线解码器、聊天机器人或共享剪贴板。仅接受自己电脑展示的二维码，核对 WSS 与 STUN 地址。
4. 允许通知以查看媒体控制。手机会探测 STUN 公网 IPv4，无结果时检查 DNS、IPv4、UDP 放行和 STUN 服务。信令出口由服务器观察，可能与 UDP 出口不同。IPv6 仅显示当前接口的全局地址，音频协商使用 IPv4。
5. 确认电脑弹窗中的 **16 位十六进制手机指纹** 和手机屏幕完全一致，再授权。用“复制 STUN 公网 IPv4”取得需要设置 DIRECT 的地址，参照 [路由教程](v2rayn-direct.md) 配置电脑并确认。不要把信令出口当作 STUN 地址。码过期或误拒绝时，在电脑重新生成。
6. 建立连接后先低音量测试。P2P 表示 WebRTC 没用 TURN，系统代理出口请在电脑另行核验。手机探测到新 IPv4 会重新发起协商，按电脑提示更新直连规则。手机流量卡可能因对端不同而使用不同 NAT 出口，此时电脑的 IP 限制可能阻止连接。

## 收听与隐私

- “暂停”关闭本地播放，连接仍消耗流量。“断开”停止接收和前台服务。默认下次打开应用时自动连接，设置可关闭。未实现开机自启。
- 使用通知、锁屏媒体控件、耳机按键或应用按钮操作。默认耳机断开时暂停，重新接好后手动恢复。厂商可能在音频路由切换前后延迟通知。摘下耳机但仍连接时，自动暂停取决于耳机自身的佩戴检测与媒体按键事件。需要确保绝不外放时先主动暂停。
- 临时音频焦点丢失时暂停，重新获得焦点后尝试恢复。永久焦点丢失需要手动恢复。锁屏后若系统结束服务，检查厂商的后台播放和电池优化设置。
- 流量统计取 WebRTC 接收 RTP 音频载荷，按本地日期累计，不含协议头、探测、信令和系统其他应用。RTT 是 ICE 往返时间，不含编解码、缓冲和蓝牙延迟。没有统计时显示空值。
- “取消配对”清除本机绑定及 Android Keystore 身份。务必在电脑同时撤销授权。卸载时在系统应用管理中选择 AudioLink 并卸载。

## 构建与签名

安装 JDK 17、Android SDK Platform 35、Build Tools 34.0.0 和 35.0.0。脚本优先读取 ANDROID_HOME，其次读取 ANDROID_SDK_ROOT 或默认 Windows SDK 路径。Gradle Wrapper 首次运行需要下载依赖。

```powershell
.\scripts\build-android.ps1
# 可选，检查完整 lint 和未签名 release
Push-Location android
.\gradlew.bat :app:lintDebug :app:assembleRelease
Pop-Location
```

正式签名示例，密钥仅生成一次，在项目外安全备份。交互式输入密码，不要写入脚本、Git、日志或命令行参数。

```powershell
$key = Join-Path $HOME 'AudioLink-production.jks'
keytool -genkeypair -keystore $key -alias audiolink -keyalg RSA -keysize 3072 -validity 10000
.\scripts\build-android.ps1 -Release -KeyStore $key
```

输出 `dist/android/AudioLink-release.apk`。调试签名与正式签名不能覆盖安装，切换前先撤销配对、卸载旧版，重新安装配对。后续升级保持同一私钥并递增 versionCode。构建脚本运行 JVM 单元测试、验证签名并检查麦克风权限。设备端蓝牙、扫码、切网、跨网和锁屏仍需实机验证。
