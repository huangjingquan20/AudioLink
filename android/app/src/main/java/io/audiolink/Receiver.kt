package io.audiolink

import android.os.Handler
import android.os.Looper
import org.webrtc.*

internal fun stereo(sdp: String): String {
    val rtp = Regex("""(?im)^a=rtpmap:(\d+) opus/48000/2""").find(sdp) ?: error("Opus")
    val fmtp = "a=fmtp:${rtp.groupValues[1]} "
    val lines = sdp.trimEnd().lines().toMutableList()
    val index = lines.indexOfFirst { it.startsWith(fmtp) }
    if (index < 0) {
        lines.add(lines.indexOfFirst { it.startsWith(rtp.value) } + 1, fmtp + "stereo=1")
    } else {
        val params = lines[index].removePrefix(fmtp).split(';').filterNot {
            it.trim().startsWith("stereo=", ignoreCase = true)
        }
        lines[index] = fmtp + (params + "stereo=1").joinToString(";")
    }
    return lines.joinToString("\r\n", postfix = "\r\n")
}

class Receiver(
    factory: PeerConnectionFactory, stun: String, paused: Boolean,
    private val answer: (String) -> Unit,
    private val state: (PeerConnection.PeerConnectionState) -> Unit,
    private val failure: (String) -> Unit
) : PeerConnection.Observer {
    private val main = Handler(Looper.getMainLooper())
    private var closed = false
    private var sent = false
    private var allowPartial = false
    private val gatheringDeadline = Runnable {
        dispatch {
            allowPartial = true
            maybeSend()
        }
    }
    private val peer: PeerConnection
    init {
        val config = PeerConnection.RTCConfiguration(listOf(PeerConnection.IceServer.builder(stun).createIceServer())).apply {
            sdpSemantics = PeerConnection.SdpSemantics.UNIFIED_PLAN
            tcpCandidatePolicy = PeerConnection.TcpCandidatePolicy.DISABLED
            maxIPv6Networks = 0
            audioJitterBufferFastAccelerate = true
        }
        peer = requireNotNull(factory.createPeerConnection(config, this))
        peer.setAudioRecording(false)
        peer.setAudioPlayout(!paused)
    }

    // Schedule all native callbacks on the service thread. Never dispose on a WebRTC callback stack.
    private fun dispatch(block: () -> Unit) {
        main.post { if (!closed) runCatching(block).onFailure { failure("WebRTC 协商失败") } }
    }

    fun negotiate(sdp: String) {
        require(sdp.lines().filter { it.startsWith("m=") }.single().startsWith("m=audio "))
        require(!sdp.contains(" typ relay", true))
        peer.setRemoteDescription(Sdp {
            peer.createAnswer(Sdp { result ->
                val desc = SessionDescription(SessionDescription.Type.ANSWER, stereo(result!!.description))
                peer.setLocalDescription(Sdp {
                    maybeSend()
                    if (!sent) main.postDelayed(gatheringDeadline, 2000)
                }, desc)
            }, MediaConstraints())
        }, SessionDescription(SessionDescription.Type.OFFER, sdp))
    }

    private inner class Sdp(val done: (SessionDescription?) -> Unit) : SdpObserver {
        override fun onCreateSuccess(value: SessionDescription) = dispatch { done(value) }
        override fun onSetSuccess() = dispatch { done(null) }
        override fun onCreateFailure(error: String) = dispatch { failure("生成 SDP 失败") }
        override fun onSetFailure(error: String) = dispatch { failure("设置 SDP 失败") }
    }

    private fun maybeSend() {
        if (sent) return
        // A tethering interface can keep gathering open until ICE fails.
        val complete = peer.iceGatheringState() == PeerConnection.IceGatheringState.COMPLETE
        if (!complete && !allowPartial) return
        val local = peer.localDescription?.description ?: return
        if (!complete && local.lineSequence().none { it.startsWith("a=candidate:") && it.contains(" typ srflx") }) return
        require(!local.contains(" typ relay", true))
        main.removeCallbacks(gatheringDeadline)
        sent = true
        answer(local)
    }

    fun poll(update: (Map<String, Any>, Double?) -> Unit) {
        peer.getStats { report ->
            val entries = report.statsMap.values
            val audio = entries.firstOrNull { it.type == "inbound-rtp" && it.members["kind"] == "audio" }
            val id = entries.firstOrNull { it.type == "transport" }?.members?.get("selectedCandidatePairId")
            val pair = entries.firstOrNull { it.type == "candidate-pair" && it.id == id }
            val seconds = pair?.members?.get("currentRoundTripTime") as? Number
            if (audio != null) dispatch { update(audio.members, seconds?.toDouble()) }
        }
    }

    fun play(on: Boolean) = peer.setAudioPlayout(on)
    fun close() {
        closed = true
        main.removeCallbacks(gatheringDeadline)
        peer.dispose()
    }

    override fun onConnectionChange(value: PeerConnection.PeerConnectionState) = dispatch { state(value) }
    override fun onIceGatheringChange(value: PeerConnection.IceGatheringState) = dispatch { maybeSend() }
    override fun onIceConnectionChange(value: PeerConnection.IceConnectionState) {}
    override fun onIceConnectionReceivingChange(value: Boolean) {}
    override fun onSignalingChange(value: PeerConnection.SignalingState) {}
    override fun onIceCandidate(candidate: IceCandidate) = dispatch { if (allowPartial) maybeSend() }
    override fun onIceCandidatesRemoved(candidates: Array<out IceCandidate>) {}
    override fun onAddStream(stream: MediaStream) {}
    override fun onRemoveStream(stream: MediaStream) {}
    override fun onDataChannel(channel: DataChannel) {}
    override fun onRenegotiationNeeded() {}
}
