package app.mobile.agent

import java.io.FileNotFoundException
import java.net.URL
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertThrows
import org.junit.Test

class OneFileServerTest {
    @Test
    fun givesTheFileOnceAndOnlyToWhoeverKnowsItsAddress() {
        OneFileServer(byteArrayOf(1, 2, 3)).use { server ->
            val base = "http://127.0.0.1:${server.port}"
            assertThrows(FileNotFoundException::class.java) { URL("$base/guess").readBytes() }
            assertArrayEquals(byteArrayOf(1, 2, 3), URL("$base/${server.path}").readBytes())
        }
    }
}
