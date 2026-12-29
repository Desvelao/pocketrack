package app.mobile.hosting

import app.mobile.agent.AgentRefused
import app.mobile.agent.HostApi
import app.mobile.core.HostMode
import app.mobile.core.HostProblem
import app.mobile.core.HotspotWish
import app.mobile.core.PhoneAddress
import app.mobile.core.Problem
import app.mobile.core.Server
import app.mobile.core.ServerState
import app.mobile.core.WifiNetwork
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.withContext
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class HostControllerTest {
    private val calls = mutableListOf<String>()

    private val agent = object : HostApi {
        var state = ServerState.STOPPED
        var removed = false
        var refusal: String? = null
        var starting: CompletableDeferred<Unit>? = null
        var asking: CompletableDeferred<Unit>? = null

        override suspend fun server(id: String): Server {
            if (removed) throw AgentRefused(404, Problem("no such server"))
            return Server(id, "Web", state = state)
        }

        override suspend fun start(id: String): Server {
            calls += "start"
            refusal?.let { throw AgentRefused(422, Problem(it)) }
            starting?.let { withContext(NonCancellable) { it.await() } } // the request is on its way
            state = ServerState.RUNNING
            calls += "started"
            return server(id)
        }

        override suspend fun stop(id: String): Server {
            calls += "stop"
            return server(id)
        }

        override suspend fun setHostAddress(address: String) { calls += "address $address" }

        override suspend fun exposed(id: String): List<Int> {
            asking?.await()
            return emptyList()
        }
    }

    private val network = object : HostNetwork {
        var stopped: () -> Unit = {}
        override suspend fun start(wish: HotspotWish, onStopped: () -> Unit) = WifiNetwork("phone", "password").also { stopped = onStopped }
        override fun stop() {}
        override fun addresses(mode: HostMode) = listOf(PhoneAddress("wlan0", "192.168.1.2"))
    }

    private val keeper = object : HostKeeper {
        override fun start() {}
        override fun stop() {}
    }

    private fun TestScope.controller(): HostController {
        val dispatcher = StandardTestDispatcher(testScheduler)
        return HostController(
            keeper, agent, flowOf(HotspotWish()), flowOf(WifiNetwork("", "")), network, TestScope(dispatcher), dispatcher,
        )
    }

    @Test
    fun stoppingEndsTheServerThatHostingStarted() = runTest {
        val host = controller()
        host.start("web", HostMode.WIFI)
        advanceTimeBy(5_000)
        assertEquals("192.168.1.2", host.state.value.address)
        host.stop()
        advanceUntilIdle()
        assertEquals(listOf("address 192.168.1.2", "start", "started", "stop", "address "), calls)
    }

    @Test
    fun aStoppedServerStaysStoppedUntilAskedFor() = runTest {
        val host = controller()
        host.start("web", HostMode.WIFI)
        advanceTimeBy(5_000)
        agent.state = ServerState.FAILED
        advanceTimeBy(5_000)
        assertEquals(1, calls.count { it == "start" })
        assertEquals(ServerState.FAILED, host.state.value.server?.state)
        host.startServer()
        advanceTimeBy(5_000)
        assertEquals(2, calls.count { it == "start" })
        assertEquals(true, host.state.value.tried)
        host.stop()
        advanceUntilIdle()
    }

    @Test
    fun aRefusedStartIsSaidAndNotRepeated() = runTest {
        val host = controller()
        agent.refusal = "port 8080 is in use"
        host.start("web", HostMode.WIFI)
        advanceTimeBy(10_000)
        assertEquals("port 8080 is in use", host.state.value.refused)
        assertNull(host.state.value.problem)
        assertEquals("192.168.1.2", host.state.value.address)
        assertEquals(true, host.state.value.tried)
        assertEquals(1, calls.count { it == "start" })
        agent.refusal = null
        host.startServer()
        advanceTimeBy(5_000)
        assertNull(host.state.value.refused)
        assertEquals(ServerState.RUNNING, host.state.value.server?.state)
        host.stop()
        advanceUntilIdle()
    }

    @Test
    fun aServerThatRanBeforeGoesOn() = runTest {
        val host = controller()
        agent.state = ServerState.RUNNING
        host.start("web", HostMode.WIFI)
        advanceTimeBy(5_000)
        host.stop()
        advanceUntilIdle()
        assertEquals(listOf("address 192.168.1.2", "address "), calls)
    }

    @Test
    fun aStopDuringTheStartComesAfterIt() = runTest {
        val host = controller()
        agent.starting = CompletableDeferred()
        host.start("web", HostMode.WIFI)
        runCurrent()
        host.stop()
        runCurrent()
        assertEquals(listOf("address 192.168.1.2", "start"), calls)
        agent.starting!!.complete(Unit)
        advanceUntilIdle()
        assertEquals(listOf("address 192.168.1.2", "start", "started", "stop", "address "), calls)
    }

    @Test
    fun aHotspotThatStopsDuringACallStaysReported() = runTest {
        val host = controller()
        agent.asking = CompletableDeferred()
        host.start("web", HostMode.APP)
        runCurrent()
        network.stopped()
        agent.asking!!.complete(Unit)
        advanceTimeBy(5_000)
        assertEquals(HostProblem.HOTSPOT_STOPPED, host.state.value.problem)
        assertNull(host.state.value.address)
        host.stop()
        advanceUntilIdle()
    }

    @Test
    fun aRemovedServerEndsHosting() = runTest {
        val host = controller()
        host.start("web", HostMode.WIFI)
        advanceTimeBy(5_000)
        agent.removed = true
        advanceUntilIdle()
        assertNull(host.state.value.serverId)
    }
}
