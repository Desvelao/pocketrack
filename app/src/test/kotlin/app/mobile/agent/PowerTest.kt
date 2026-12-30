package app.mobile.agent

import app.mobile.core.AgentScripts
import app.mobile.core.AgentStatus
import app.mobile.core.Problem
import app.mobile.core.Server
import app.mobile.core.ServerState
import app.mobile.data.PowerSettings
import app.mobile.termux.TermuxApi
import app.mobile.termux.TermuxResult
import java.io.IOException
import kotlin.time.Duration
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Test

class PowerTest {
    private class Phone : TermuxApi, Installer, SetupApi, PowerSettings {
        val calls = mutableListOf<String>()
        var online = true
        var answer: TermuxResult? = TermuxResult(0, "", "")
        val states = linkedMapOf("web" to ServerState.RUNNING, "db" to ServerState.WAITING, "old" to ServerState.STOPPED)
        /** Servers that do not stop, and servers that are refused. */
        var stuck = false
        var refused = emptySet<String>()

        override val isInstalled = true
        override val isPermitted = true
        override val isBatteryUnrestricted = true
        override suspend fun run(script: String, timeout: Duration) = answer.also {
            calls += when (script) {
                AgentScripts.stop("app") -> "agent stop"
                AgentScripts.stopAgent("app", true) -> "stop agent, awake"
                AgentScripts.stopAgent("app", false) -> "stop agent"
                AgentScripts.WAKE_LOCK -> "lock"
                else -> script
            }
        }

        override suspend fun install() = error("not used by this test")
        override suspend fun statusOrNull() = if (online) AgentStatus("1") else null
        var broken = false
        override suspend fun wake(): AgentStatus {
            calls += "wake"
            if (broken) throw IOException("no agent")
            online = true
            return AgentStatus("1")
        }

        override suspend fun status() = AgentStatus("1")
        override suspend fun create(manifest: String) = error("not used by this test")
        override suspend fun servers() = states.map { (id, state) -> Server(id, id, state = state) }
        override suspend fun server(id: String) = servers().first { it.id == id }
        override suspend fun start(id: String): Server {
            calls += "start $id"
            if (id in refused) throw AgentRefused(422, Problem("no image"))
            if (id !in states) throw AgentRefused(404, Problem("not found"))
            states[id] = ServerState.RUNNING
            return server(id)
        }
        override suspend fun stop(id: String): Server {
            calls += "stop $id"
            if (!stuck) states[id] = ServerState.STOPPED
            return server(id)
        }
        override suspend fun delete(id: String) = error("not used by this test")
        override suspend fun logs(id: String, service: String?) = error("not used by this test")

        override val off = MutableStateFlow(false)
        override val resume = MutableStateFlow(emptySet<String>())
        override val rememberWakeLock = MutableStateFlow(false)
        override val letSleep = MutableStateFlow(false)
        override val agentStopped = MutableStateFlow(false)
        override suspend fun setOff(off: Boolean) { this.off.value = off }
        override suspend fun setAgentStopped(stopped: Boolean) { agentStopped.value = stopped }
        override suspend fun setResume(ids: Set<String>) { resume.value = ids }
        override suspend fun setLetSleep(letSleep: Boolean) { this.letSleep.value = letSleep }
    }

    private fun power(phone: Phone) = Power(phone, phone, phone, phone, { "app" }, { phone.calls += "unpublish" })

    @Test
    fun everythingIsStoppedAndStartedAsItWas() = runTest {
        val phone = Phone().apply { online = false; agentStopped.value = true }
        assertNull(power(phone).turnOff())
        assertEquals(false, phone.agentStopped.value)
        assertEquals(listOf("unpublish", "wake", "stop web", "stop db", "agent stop"), phone.calls)
        assertEquals(true, phone.off.value)
        assertEquals(setOf("web", "db"), phone.resume.value)

        phone.calls.clear()
        assertNull(power(phone).turnOn())
        assertEquals(listOf("wake", "start web", "start db", "lock"), phone.calls)
        assertEquals(false, phone.off.value)
        assertEquals(emptySet<String>(), phone.resume.value)
    }

    @Test
    fun aRememberedLetSleepStaysAsleep() = runTest {
        val phone = Phone().apply { resume.value = setOf("web"); rememberWakeLock.value = true; letSleep.value = true }
        assertNull(power(phone).turnOn())
        assertEquals(listOf("wake", "start web"), phone.calls)
    }

    @Test
    fun whatCannotBeStoppedLeavesTheAppOn() = runTest {
        val phone = Phone().apply { stuck = true }
        assertNotNull(power(phone).turnOff())
        assertEquals(false, phone.off.value)
        assertEquals(setOf("web", "db"), phone.resume.value)
        assertEquals(false, "agent stop" in phone.calls)

        // Termux stays silent: the servers are stopped, and the next attempt still knows them.
        phone.stuck = false
        phone.answer = null
        assertNotNull(power(phone).turnOff())
        assertEquals(false, phone.off.value)
        assertEquals(setOf("web", "db"), phone.resume.value)
    }

    @Test
    fun theAgentStopsAloneAndKeepsThePhoneAwakeForServers() = runTest {
        val phone = Phone()
        assertNull(power(phone).stopAgent())
        assertEquals(listOf("stop agent, awake"), phone.calls)
        assertEquals(true, phone.agentStopped.value)

        phone.calls.clear()
        assertNull(power(phone).startAgent())
        assertEquals(listOf("wake"), phone.calls)
        assertEquals(false, phone.agentStopped.value)

        phone.calls.clear()
        phone.states.keys.toList().forEach { phone.states[it] = ServerState.STOPPED }
        assertNull(power(phone).stopAgent())
        assertEquals(listOf("stop agent"), phone.calls)
    }

    @Test
    fun aStopOrStartThatFailsChangesNothing() = runTest {
        val phone = Phone().apply { answer = null }
        assertNotNull(power(phone).stopAgent())
        assertEquals(false, phone.agentStopped.value)

        phone.agentStopped.value = true
        phone.broken = true
        assertNotNull(power(phone).startAgent())
        assertEquals(true, phone.agentStopped.value)
    }

    @Test
    fun aServerThatIsGoneIsSkippedAndARefusalIsSaid() = runTest {
        val phone = Phone().apply { resume.value = setOf("gone", "web"); refused = setOf("web") }
        assertEquals(Failure(reason = "web: no image"), power(phone).turnOn())
        assertEquals(emptySet<String>(), phone.resume.value)
    }
}
