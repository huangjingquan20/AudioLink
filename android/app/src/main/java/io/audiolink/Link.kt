package io.audiolink

import android.os.*
import okhttp3.*
import org.json.JSONObject
import org.webrtc.PeerConnection.PeerConnectionState
import org.webrtc.PeerConnectionFactory
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit

class Link(
    private val factory: PeerConnectionFactory,
    private val identity: Identity,
    private val pair: Pairing,
    private val player: Player
) {
    private val main = Handler(Looper.getMainLooper())
    private val probes = Executors.newSingleThreadExecutor()
    private val client = OkHttpClient.Builder().pingInterval(20, TimeUnit.SECONDS)
        .followRedirects(false).build()
    private var attempt = 0
    private var generation = 0
    private var socket: WebSocket? = null
    private var receiver: Receiver? = null
    private var nonce = ""
    private var connected = false
    private val statsPoll = Runnable { poll() }

    private fun reset() {
        generation++
        main.removeCallbacksAndMessages(null)
        socket?.cancel()
        socket = null
        resetPeer()
    }

    private fun resetPeer() {
        main.removeCallbacks(statsPoll)
        receiver?.close()
        receiver = null
        connected = false
        nonce = ""
        player.resetMetrics()
    }

    fun stop() {
        reset()
        probes.shutdownNow()
        client.connectionPool.evictAll()
    }

    fun play(enabled: Boolean) = receiver?.play(enabled)

    private fun fail(message: String) {
        reset()
        val seconds = 1 shl minOf(6, ++attempt)
        player.status("$message · ${seconds} 秒后重试")
        main.postDelayed({ start() }, seconds * 1000L)
    }

    private fun probe(first: Boolean) {
        val epoch = generation
        probes.submit {
            val ip = runCatching { Stun.discover(pair.stun) }.getOrNull()
            main.post {
                if (generation != epoch) return@post
                if (ip == null) {
                    if (first) return@post fail("STUN 不可达，请检查 IPv4 和 UDP")
                } else {
                    val changed = ip != Player.ip
                    Player.ip = ip
                    if (first) open()
                    else if (changed) return@post fail("公网 IP 变化，请在电脑更新直连规则")
                }
                main.postDelayed({ probe(false) }, 60000)
            }
        }
    }

    fun start() {
        reset()
        if (!player.trusted() && !pair.validNow()) {
            player.expire()
            return
        }
        if (!player.trusted()) {
            main.postDelayed({
                if (!player.trusted()) { reset(); player.expire() }
            }, (pair.expires * 1000 - System.currentTimeMillis()).coerceIn(0, 86400000))
        }
        player.status("正在检测 STUN 出口")
        probe(true)
    }

    private fun open() {
        player.status("正在连接信令服务")
        val request = Request.Builder().url(pair.url).build()
        socket = client.newWebSocket(request, object : WebSocketListener() {
            fun accept(ws: WebSocket, handler: () -> Unit) {
                main.post {
                    if (ws === socket) runCatching(handler).onFailure { fail("身份验证或信令格式错误") }
                }
            }

            override fun onOpen(ws: WebSocket, response: Response) = accept(ws) {
                check(ws.send(JSONObject().put("type", "join").put("room", pair.room).put("role", "phone").toString()))
                player.status("等待电脑上线")
            }

            override fun onMessage(ws: WebSocket, text: String) = accept(ws) {
                require(text.length <= 65536)
                val envelope = JSONObject(text)
                when (envelope.getString("type")) {
                    "joined" -> Player.observed = envelope.optString("ip")
                    "ready" -> {
                        if (connected || nonce.isNotEmpty()) return@accept
                        nonce = identity.nonce()
                        val payload = JSONObject().put("key", identity.key).put("name", Build.MODEL.take(48))
                            .put("nonce", nonce).put("ip", Player.ip)
                        check(ws.send(identity.sign(pair.room, "hello", payload)))
                        player.status("请在电脑核对指纹及直连 IP")
                    }
                    "offer" -> {
                        require(nonce.isNotEmpty() && receiver == null)
                        val offer = pair.offer(envelope, nonce)
                        require(player.trusted() || pair.validNow())
                        player.trust()
                        negotiate(ws, offer.getString("challenge"), offer.getString("sdp"))
                    }
                    "error" -> if (!connected) fail("信令拒绝，请检查房间或设备占用")
                    "left" -> {
                        // Keep the room open for a fresh ready/hello exchange
                        // when Windows starts another sending session.
                        resetPeer()
                        attempt = 0
                        player.status("等待电脑上线")
                    }
                }
            }

            override fun onFailure(ws: WebSocket, t: Throwable, response: Response?) = accept(ws) {
                signalLost(if (t is javax.net.ssl.SSLException) "TLS 证书校验失败" else "信令连接中断")
            }

            override fun onClosing(ws: WebSocket, code: Int, reason: String) = accept(ws) {
                ws.close(1000, null)
                signalLost("服务器关闭连接")
            }
        })
    }

    private fun signalLost(reason: String) {
        if (connected) {
            socket = null
            player.status("P2P 已连接 · 信令暂时离线")
        } else fail(reason)
    }

    private fun negotiate(ws: WebSocket, challenge: String, sdp: String) {
        player.status("正在收集 UDP 候选地址")
        val next = Receiver(factory, pair.stun, player.paused, { answer ->
            val payload = JSONObject().put("challenge", challenge).put("sdp", answer)
            check(ws.send(identity.sign(pair.room, "answer", payload)))
            player.status("正在进行 ICE 连接检查")
        }, ::connection, ::fail)
        receiver = next
        next.negotiate(sdp)
        main.postDelayed({
            if (receiver === next && !connected) fail("ICE 超时，请检查 NAT、UDP 和直连规则")
        }, 30000)
        poll()
    }

    private fun poll() {
        receiver?.poll(player::metrics)
        main.postDelayed(statsPoll, 2000)
    }

    private fun connection(state: PeerConnectionState) {
        when (state) {
            PeerConnectionState.CONNECTED -> {
                connected = true
                attempt = 0
                player.status("P2P 已连接 · DTLS-SRTP")
            }
            PeerConnectionState.DISCONNECTED -> {
                connected = false
                player.status("连接中断，等待恢复")
                val disconnected = receiver
                main.postDelayed({
                    if (receiver === disconnected && !connected) fail("P2P 连接中断")
                }, 6000)
            }
            PeerConnectionState.FAILED, PeerConnectionState.CLOSED ->
                fail("ICE 失败，请检查 UDP、NAT 和直连规则")
            else -> Unit
        }
    }
}
