package io.audiolink

import java.net.*
import java.nio.ByteBuffer
import java.security.SecureRandom

object Stun {
    private const val COOKIE = 0x2112A442
    val target = Regex("""stun:([a-zA-Z0-9.-]{1,253}):([0-9]{1,5})""")

    fun discover(uri: String): String {
        val (host, port) = requireNotNull(target.matchEntire(uri)).destructured
        val address = InetAddress.getAllByName(host).first { it is Inet4Address }
        val id = ByteArray(12).also(SecureRandom()::nextBytes)
        val request = ByteBuffer.allocate(20).putInt(0x00010000).putInt(COOKIE).put(id).array()
        DatagramSocket().use { socket ->
            socket.connect(address, port.toInt())
            repeat(3) {
                socket.soTimeout = 750 shl it
                socket.send(DatagramPacket(request, request.size))
                val packet = DatagramPacket(ByteArray(1500), 1500)
                try {
                    socket.receive(packet)
                    return parse(ByteBuffer.wrap(packet.data, 0, packet.length), id)
                } catch (_: SocketTimeoutException) { }
            }
        }
        throw SocketTimeoutException()
    }

    fun parse(buffer: ByteBuffer, id: ByteArray): String {
        require(buffer.short.toInt() == 0x101)
        val size = buffer.short.toInt()
        require(size >= 0 && size == buffer.remaining() - 16 && buffer.int == COOKIE)
        val tx = ByteArray(12)
        buffer.get(tx)
        require(tx.contentEquals(id))
        while (buffer.remaining() >= 4) {
            val type = buffer.short.toInt()
            val n = buffer.short.toInt()
            require(n in 0..buffer.remaining())
            if (type == 0x20 && n == 8 && buffer.short.toInt() == 1) {
                buffer.short
                val bytes = ByteBuffer.allocate(4).putInt(buffer.int xor COOKIE).array()
                return InetAddress.getByAddress(bytes).hostAddress!!
            }
            buffer.position(buffer.position() + ((n + 3) and -4))
        }
        error("Missing XOR-MAPPED-ADDRESS")
    }
}
