package app.mobile.agent

import app.mobile.R
import com.sun.net.httpserver.HttpHandler
import com.sun.net.httpserver.HttpServer
import com.sun.net.httpserver.HttpsConfigurator
import com.sun.net.httpserver.HttpsServer
import java.io.IOException
import java.net.InetSocketAddress
import java.util.concurrent.CountDownLatch
import java.util.concurrent.Executors
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.withTimeout
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test

class AgentClientTest {
    private var code = 200
    private var answer = ""
    private var hold: () -> Unit = {}
    private val release = CountDownLatch(1)
    private val own = TestCertificate()
    private val server = HttpsServer.create(InetSocketAddress("127.0.0.1", 0), 0).apply {
        httpsConfigurator = HttpsConfigurator(own.context)
        createContext("/") { exchange ->
            exchange.requestBody.readBytes()
            hold()
            val body = answer.toByteArray()
            exchange.sendResponseHeaders(code, body.size.toLong())
            exchange.responseBody.use { it.write(body) }
        }
        executor = Executors.newCachedThreadPool()
        start()
    }
    private val client = AgentClient({ "token" }, { own.pem }, server.address.port)

    @After fun stop() {
        release.countDown()
        server.stop(0)
    }

    @Test
    fun answersOfAnotherProgramAreIoErrors() = runTest {
        for (text in listOf("<html>hello</html>", "", "{}", "[1]", "\"text\"")) {
            answer = text
            val calls = listOf<suspend () -> Unit>(
                { client.status() }, { client.servers() }, { client.upload("x".byteInputStream()) {} },
            )
            for (call in calls) {
                try {
                    call()
                    // "{}" is a valid list of images: every field has a default.
                    if (text != "{}") fail("accepted $text")
                } catch (_: IOException) {
                }
            }
        }
    }

    @Test
    fun cancellingInterruptsACallThatWaits() = runBlocking {
        val asked = CountDownLatch(1)
        hold = { asked.countDown(); release.await() }
        val call = launch(Dispatchers.Default) { client.status() }
        asked.await()
        call.cancel()
        withTimeout(5_000) { call.join() } // the read timeout is longer
        assertTrue(call.isCancelled)
    }

    @Test
    fun aRefusalBeforeAllOfAnUploadIsSentKeepsItsReason() = runTest {
        server.removeContext("/")
        server.createContext("/") { exchange ->
            val body = """{"error":"no space"}""".toByteArray()
            exchange.sendResponseHeaders(507, body.size.toLong())
            exchange.responseBody.use { it.write(body) }
            exchange.close() // without reading what is still on its way
        }
        try {
            client.upload(ByteArray(32 shl 20).inputStream()) {}
            fail("not refused")
        } catch (e: AgentRefused) {
            assertEquals("no space", e.message)
        }
    }

    @Test
    fun anotherProgramOnThePortGetsNothing() = runTest {
        var requests = 0
        val handler = HttpHandler { requests++; it.sendResponseHeaders(200, -1); it.close() }
        val other = TestCertificate()
        val encrypted = HttpsServer.create(InetSocketAddress("127.0.0.1", 0), 0)
        encrypted.httpsConfigurator = HttpsConfigurator(other.context)
        val plain = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
        for (impostor in listOf(encrypted, plain)) {
            impostor.createContext("/", handler)
            impostor.start()
            val client = AgentClient({ "token" }, { own.pem }, impostor.address.port)
            val calls = listOf<suspend () -> Unit>({ client.status() }, { client.upload("x".byteInputStream()) {} })
            for (call in calls) {
                try {
                    call()
                    fail("accepted")
                } catch (_: AgentUntrusted) {
                }
            }
            impostor.stop(0)
        }
        assertEquals(0, requests)
    }

    @Test
    fun nothingIsSentBeforeTheCertificateIsKnown() = runTest {
        try {
            AgentClient({ "token" }, { null }, server.address.port).status()
            fail("sent")
        } catch (e: AppFailure) {
            assertEquals(R.string.error_not_installed, e.text)
        }
    }

    @Test
    fun aRefusalKeepsItsReason() = runTest {
        code = 409
        answer = """{"error":"it is busy"}"""
        try {
            client.status()
            fail("not refused")
        } catch (e: AgentRefused) {
            assertEquals("it is busy", e.message)
        }
    }
}
