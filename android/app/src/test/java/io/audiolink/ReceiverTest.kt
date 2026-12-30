package io.audiolink

import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test
import java.nio.ByteBuffer
import java.security.KeyPairGenerator
import java.security.Signature
import java.util.Base64

class ReceiverTest {
    private val tx = ByteArray(12) { it.toByte() }
    private fun response(): ByteBuffer {
        val buffer = ByteBuffer.allocate(40).putInt(0x01010014).putInt(0x2112A442).put(tx)
            .putInt(0x00060003).putInt(0).putInt(0x00200008).putInt(0x00012000)
            .putInt(0xcb007119.toInt() xor 0x2112A442)
        buffer.rewind()
        return buffer
    }

    @Test fun xorAddressAndPadding() = assertEquals("203.0.113.25", Stun.parse(response(), tx))
    @Test fun rejectMismatchedTransactionsAndInvalidLengths() {
        assertThrows(IllegalArgumentException::class.java) { Stun.parse(response(), ByteArray(12)) }
        assertThrows(IllegalArgumentException::class.java) { Stun.parse(response().putInt(20, 0x0006ffff), tx) }
    }

    @Test fun stereoNegotiation() {
        val rtp = "a=rtpmap:111 opus/48000/2\r\n"
        assertEquals(rtp + "a=fmtp:111 stereo=1\r\n", stereo(rtp))
        val result = stereo(rtp + "a=fmtp:111 stereo=0;useinbandfec=1\r\n")
        assertEquals(rtp + "a=fmtp:111 useinbandfec=1;stereo=1\r\n", result)
        assertEquals(result, stereo(result))
        assertThrows(IllegalStateException::class.java) { stereo("a=rtpmap:0 PCMU/8000") }
    }

    @Test fun verifyRoomNonceAndSignedPayload() {
        val pc = KeyPairGenerator.getInstance("EC").run { initialize(256); generateKeyPair() }
        val room = "b".repeat(32)
        val nonce = "a".repeat(32)
        val qr = JSONObject().put("url", "wss://example.org/ws").put("room", room)
            .put("stun", "stun:example.org:3478").put("expires", 1L)
            .put("key", Base64.getEncoder().encodeToString(pc.public.encoded))
        val pair = Pairing(qr.toString())
        assertFalse(pair.validNow())
        val data = Base64.getEncoder().encodeToString(JSONObject().put("nonce", nonce)
            .put("challenge", room).put("sdp", "signed").toString().toByteArray())
        val sig = Signature.getInstance("SHA256withECDSA").run {
            initSign(pc.private)
            update("offer\n$room\n$data".toByteArray())
            Base64.getEncoder().encodeToString(sign())
        }
        val message = JSONObject().put("data", data).put("sig", sig)
        assertEquals("signed", pair.offer(message, nonce).getString("sdp"))
        assertThrows(IllegalArgumentException::class.java) { pair.offer(message, room) }
        val other = Pairing(qr.put("room", nonce).toString())
        assertThrows(IllegalArgumentException::class.java) { other.offer(message, nonce) }
        assertThrows(IllegalArgumentException::class.java) { pair.offer(message.put("data", "e30="), nonce) }
        assertThrows(IllegalArgumentException::class.java) { Pairing(qr.put("stun", "turn:example.org:3478").toString()) }
    }
}
