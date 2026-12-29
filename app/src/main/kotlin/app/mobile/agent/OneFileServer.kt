package app.mobile.agent

import java.net.InetAddress
import java.net.ServerSocket
import java.security.SecureRandom
import kotlin.concurrent.thread

/** Gives the agent to Termux once, on an address of this phone that nobody can guess. */
class OneFileServer(private val content: ByteArray) : AutoCloseable {
    private val socket = ServerSocket(0, 4, InetAddress.getByName("127.0.0.1"))
    val port: Int get() = socket.localPort
    val path: String = ByteArray(16).also { SecureRandom().nextBytes(it) }.joinToString("") { "%02x".format(it) }

    init {
        thread(isDaemon = true, name = "agent-download") { runCatching { serve() } } // close() ends it
    }

    private fun serve() {
        while (true) {
            val served = socket.accept().use { client ->
                client.soTimeout = 5_000
                runCatching {
                    val input = client.getInputStream().bufferedReader()
                    val request = input.readLine().orEmpty()
                    do { val header = input.readLine() } while (!header.isNullOrEmpty())
                    val found = request.startsWith("GET /$path ")
                    val out = client.getOutputStream()
                    val body = if (found) content else ByteArray(0)
                    val status = if (found) "200 OK" else "404 Not Found"
                    out.write("HTTP/1.1 $status\r\nContent-Length: ${body.size}\r\nConnection: close\r\n\r\n".toByteArray())
                    out.write(body)
                    out.flush()
                    found
                }.getOrDefault(false)
            }
            if (served) return
        }
    }

    override fun close() = socket.close()
}
