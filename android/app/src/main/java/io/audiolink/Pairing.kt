package io.audiolink

import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import org.json.JSONObject
import java.net.URI
import java.security.*
import java.security.spec.ECGenParameterSpec
import java.security.spec.X509EncodedKeySpec
import java.util.Base64

private fun String.decode64() = Base64.getDecoder().decode(this)
private fun ByteArray.b64() = Base64.getEncoder().encodeToString(this)
private fun ByteArray.hex() = joinToString("") { "%02x".format(it) }
private const val ALIAS = "AudioLink.phone.v1"

class Pairing(raw: String) {
    private val json = JSONObject(raw.also { require(it.length <= 4096) })
    val url = json.getString("url")
    val stun = json.getString("stun")
    val room = json.getString("room")
    val expires = json.getLong("expires")
    private val key = KeyFactory.getInstance("EC")
        .generatePublic(X509EncodedKeySpec(json.getString("key").decode64()))

    init {
        val uri = URI(url)
        require(uri.scheme == "wss" && !uri.host.isNullOrEmpty() && uri.userInfo == null &&
            uri.fragment == null && uri.rawQuery == null)
        require(Stun.target.matchEntire(stun)?.groupValues?.last()?.toInt() in 1..65535)
        require(room.matches(Regex("[0-9a-f]{32}")))
    }

    fun validNow() = System.currentTimeMillis() / 1000 < expires

    fun offer(envelope: JSONObject, nonce: String): JSONObject {
        val data = envelope.getString("data")
        val sig = Signature.getInstance("SHA256withECDSA")
        sig.initVerify(key)
        sig.update("offer\n$room\n$data".toByteArray())
        require(sig.verify(envelope.getString("sig").decode64()))
        val payload = JSONObject(String(data.decode64(), Charsets.UTF_8))
        require(payload.getString("nonce") == nonce)
        require(payload.getString("challenge").matches(Regex("[0-9a-f]{32}")))
        return payload
    }
}

class Identity {
    private val store = KeyStore.getInstance("AndroidKeyStore").apply {
        load(null)
        if (!containsAlias(ALIAS)) {
            val builder = KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_SIGN)
                .setAlgorithmParameterSpec(ECGenParameterSpec("secp256r1"))
                .setDigests(KeyProperties.DIGEST_SHA256)
            KeyPairGenerator.getInstance("EC", "AndroidKeyStore").apply {
                initialize(builder.build())
                generateKeyPair()
            }
        }
    }
    private val bytes = store.getCertificate(ALIAS).publicKey.encoded
    val key = bytes.b64()
    val fingerprint = MessageDigest.getInstance("SHA-256").digest(bytes).copyOf(8).hex()

    fun sign(room: String, type: String, payload: JSONObject): String {
        val data = payload.toString().toByteArray().b64()
        val signature = Signature.getInstance("SHA256withECDSA").run {
            initSign(store.getKey(ALIAS, null) as PrivateKey)
            update("$type\n$room\n$data".toByteArray())
            sign()
        }
        return JSONObject().put("type", type).put("data", data).put("sig", signature.b64()).toString()
    }

    fun revoke() = store.deleteEntry(ALIAS)
    fun nonce() = ByteArray(16).also(SecureRandom()::nextBytes).hex()
}
