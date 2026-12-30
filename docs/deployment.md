# 在 Debian 12 x86_64 上部署 AudioLink

服务仅提供 IPv4 上的 WSS 信令与 STUN Binding。无需数据库、Nginx 反向代理或 TURN。默认使用 TCP 18443 和 UDP 3478，保留现有 80、443、8443 等监听。脚本不改防火墙、代理、路由或 DNS。

## 准备

1. 为服务器配置指向公网 IPv4 的 DNS A 记录。示例域名 `audio.example.com` 必须替换。客户端用 IPv4 接入，避免填写仅有 IPv6 或经过 CDN 的地址。
2. 准备两端系统均信任的 TLS 完整证书链和匹配的无口令 PEM 私钥。证书 SAN 必须覆盖连接地址。使用 IP 连接需要有相应 IP SAN 的可信证书。当前版本未提供自签名证书固定，不能关闭验证。已有合适证书可复用，也可用 DNS 验证申请证书，无需占用 80/443。私钥留在 VPS，避免写入源码、构建目录或上传包。
3. 在 Windows 仓库根目录运行 `powershell -NoProfile -File .\scripts\build-server.ps1`。需可用的 Go 1.24+ 与 tar。脚本先执行本机测试和 vet，再交叉编译。上传生成的 `dist/server/audiolink-server-linux-amd64.tar.gz` 到 VPS，核对可信来源提供的 SHA-256。

在 VPS 的新目录中操作。以下命令假设有 sudo 权限，若使用 root 可去掉 sudo。

```sh
sha256sum audiolink-server-linux-amd64.tar.gz
mkdir audiolink-release
tar -xzf audiolink-server-linux-amd64.tar.gz -C audiolink-release
cd audiolink-release
sudo sh deploy/preflight.sh
sudo ss -lntup
sudo systemctl --failed
```

预检仅读取架构、工具、可用资源及端口。如果提示占用，先确认已有服务归属，不要强行停止。默认脚本只支持上述两个端口。预检不能排除检查后出现的竞争，实际启动时必须能同时绑定两个端口。当前部署依赖 systemd、iproute2、openssl 和 coreutils。

按本机实际管理方式在服务器本地检查 `sudo nft list ruleset`、`sudo iptables -S` 或 `sudo ufw status verbose`，另核对云防火墙。避免公开规则和日志。仅在需要时允许入站 TCP 18443 及 UDP 3478，出口固定时优先限定两端真实源地址。不要开放 TURN 媒体端口范围。手机或电脑换出口后同步复核白名单。若 WSS 经过代理，其源地址可能与 STUN 不同。STUN 仅按地址限速，无设备认证，公网开放时建议使用云侧限流，并监测异常流量。

## 安装与检查

在解压目录内运行。安装会新建 `/etc/audiolink`、`/usr/local/lib/audiolink` 及 `/etc/systemd/system/audiolink.service`。已有同名路径时停止首次安装。证书和私钥会复制为 root 专用文件，systemd 通过 LoadCredential 交给动态用户。

```sh
sudo sh deploy/install.sh /path/to/fullchain.pem /path/to/privkey.pem
sudo systemctl status audiolink.service --no-pager
sudo ss -ltn 'sport = :18443'
sudo ss -lun 'sport = :3478'
curl --fail --resolve audio.example.com:18443:127.0.0.1 https://audio.example.com:18443/healthz
```

再从外网访问 `https://audio.example.com:18443/healthz`，应返回 `ok`。这只验证 HTTPS 入口。客户端 WSS 地址为 `wss://audio.example.com:18443/ws`，STUN URI 为 `stun:audio.example.com:3478`。若客户端只要求 STUN 主机端口，填 `audio.example.com:3478`。手机端在移动网络上通过 STUN 显示出口 IPv4，才说明当时 UDP 探测成功。核实实际 DIRECT 分流仍需检查代理日志和物理出口。STUN 探测失败时核对安全组、主机防火墙、真实域名解析和 UDP 目标端口。

## 日常管理与升级

```sh
sudo systemctl start audiolink.service
sudo systemctl stop audiolink.service
sudo systemctl restart audiolink.service
sudo journalctl -u audiolink.service -n 100 --no-pager
sudo journalctl -u audiolink.service -f
```

升级前保留旧版本发布包。将新包解压到新目录，从新目录运行以下命令。升级保留现有证书。若要回滚，从旧包目录执行同一命令。更新证书时单独执行第二条命令，可接入证书工具的续期钩子。保留安装脚本及相邻二进制文件供续期调用。

```sh
sudo sh deploy/install.sh --upgrade
sudo sh deploy/install.sh --renew /path/to/fullchain.pem /path/to/privkey.pem
```

两种操作均会重启 AudioLink 并清空内存会话，完成后重复健康检查。脚本会检查证书是否过期以及公私钥是否匹配，域名和信任链由客户端验证。如果短时间内多次启动失败，修复后可运行 `sudo systemctl reset-failed audiolink.service` 再启动。

## 卸载

```sh
sudo sh deploy/uninstall.sh
```

此操作停止并禁用服务，删除软件、unit 和两份证书副本。原始证书、其他自建文件、系统日志、发布包及手工配置的云防火墙或本机规则会保留。按需删除发布包、续期钩子及专门为本服务添加的规则。

## 运行边界

服务限制同时在线 32 个 WebSocket，每个房间各一个 pc、phone，按 hello、offer、answer 顺序交换一轮签名信令。消息上限 64 KiB。握手限额为每 10 秒单 IP 20 次、全局 80 次。每 20 秒发送 Ping，60 秒未收到 Pong 时断开。STUN 每秒单 IP 最多 32 个请求，全局 256 个，报文上限 1500 字节。共享公网地址会共享限额。服务端不落盘房间、SDP 或音频，仍能看到来源地址、房间标识、候选地址和配对相关公开信息。客户端负责验签和授权。房间标识泄露可能造成占位拒绝服务，需妥善保护二维码。互联网暴露部署需额外评估可用性风险，应用层限额不涵盖 TLS 握手资源。
