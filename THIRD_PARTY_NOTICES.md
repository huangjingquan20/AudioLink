# Third-party components

The applicable upstream license texts and copyright notices are distributed with the corresponding components.

- Desktop Go modules and runtime are listed in [windows/NOTICE.txt](windows/NOTICE.txt), including Pion WebRTC, coder/websocket, go-wca, go-ole, go-webview2, win and go-qrcode. Run `scripts/windows-notices.ps1` after updating modules.
- The Windows archive includes the native x64 Opus DLL from [libopus 1.6.1.4](https://www.nuget.org/packages/libopus/1.6.1.4). See [Opus](windows/OPUS-LICENSE.txt) and [package](windows/OPUS-PACKAGE-LICENSE.txt) notices. Microsoft WebView2 Runtime is a separate system prerequisite.
- [Android notices](android/NOTICE.txt) cover WebRTC, AndroidX, Kotlin, OkHttp, Okio and ZXing. The Gradle wrapper is distributed under the [Apache License 2.0](https://www.apache.org/licenses/LICENSE-2.0).
- [Server notices](server/NOTICE.txt) cover the Go service dependencies including Gorilla WebSocket and Pion STUN.

Technical references include [Audio Share](https://github.com/mkckr0/audio-share), [SonoBus](https://github.com/sonosaurus/sonobus), [NAudio](https://github.com/naudio/NAudio), [Pion](https://github.com/pion/webrtc), [Opus](https://github.com/xiph/opus) and [WebRTC](https://webrtc.org/). The first three are reference projects and are not bundled.
