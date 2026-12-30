package app.mobile.ui

import app.mobile.R
import app.mobile.agent.Power
import app.mobile.agent.Failure
import app.mobile.agent.Installer
import app.mobile.agent.SetupApi
import app.mobile.core.AgentScripts
import app.mobile.core.AgentStatus
import app.mobile.core.Server
import app.mobile.core.ServerState
import app.mobile.core.TestServer
import app.mobile.data.PowerSettings
import app.mobile.data.SetupSettings
import app.mobile.termux.TermuxApi
import app.mobile.termux.TermuxResult
import app.mobile.ui.status.Outcome
import app.mobile.ui.status.StatusAction
import app.mobile.ui.status.StatusViewModel
import java.io.IOException
import kotlin.time.Duration
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Rule
import org.junit.Test

class StatusViewModelTest {
    @get:Rule val main = MainDispatcher()

    private class Phone : TermuxApi, Installer, SetupApi {
        val scripts = mutableListOf<String>()
        val calls = mutableListOf<String>()
        var online = false
        var answer: TermuxResult? = TermuxResult(0, "${AgentScripts.PROBE_REPLY}\n", "")
        var there = false

        override var isInstalled = true
        override var isPermitted = true
        override val isBatteryUnrestricted = false
        override suspend fun run(script: String, timeout: Duration) = answer.also { scripts += script }

        override suspend fun install() = status().also { calls += "install" }
        override suspend fun statusOrNull() = if (online) AgentStatus("1") else null
        override suspend fun wake(): AgentStatus {
            online = true
            return status()
        }

        override suspend fun status() = if (online) AgentStatus("1") else throw IOException("Failed to connect")
        override suspend fun create(manifest: String) = server(TestServer.ID).also { there = true; calls += "create" }
        override suspend fun start(id: String) = server(id)
        override suspend fun stop(id: String) = server(id).also { calls += "stop" }
        override suspend fun server(id: String) =
            Server(id, "Setup test", state = if (calls.lastOrNull() == "create") ServerState.RUNNING else ServerState.STOPPED)
        override suspend fun servers() = if (there) listOf(Server(TestServer.ID, "Setup test")) else emptyList()
        override suspend fun delete(id: String) { there = false; calls += "delete" }
        override suspend fun logs(id: String, service: String?) = ""
    }

    private class Remembered : PowerSettings {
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

    private fun model(phone: Phone, remembered: Remembered = Remembered()) = StatusViewModel(
        phone, phone, phone,
        object : SetupSettings {
            override suspend fun setOff(off: Boolean) = error("not used by this test")
            override val childProcessesConfirmed = flowOf(false)
            override val batterySkipped = flowOf(false)
            override suspend fun setSetupDone() = error("not used by this test")
            override suspend fun setChildProcessesConfirmed() {}
            override suspend fun setBatterySkipped() = error("not used by this test")
        },
        remembered, Power(phone, phone, phone, remembered, { "app" }, {}),
    )

    @Test
    fun termuxIsOnlyAskedWhileTheAgentDoesNotAnswer() = runTest {
        val phone = Phone()
        val model = model(phone)
        val watching = backgroundScope.launch { model.watch() }
        advanceTimeBy(7_000)
        assertEquals(listOf(AgentScripts.probe), phone.scripts)
        assertEquals(true, model.state.value.listening)
        assertEquals(Failure(R.string.error_agent), model.state.value.agentFailure)

        phone.online = true
        advanceTimeBy(3_000)
        assertEquals("1", model.state.value.agent?.version)
        assertNull(model.state.value.agentFailure)
        assertEquals(1, phone.scripts.size)

        phone.online = false
        phone.answer = null
        advanceTimeBy(6_000)
        assertEquals(false, model.state.value.listening)
        assertEquals(2, phone.scripts.size)
        watching.cancel()
    }

    @Test
    fun theWakeLockIsTakenAndReleased() = runTest {
        val phone = Phone()
        val model = model(phone)
        model.keepAwake()
        advanceUntilIdle()
        assertEquals(Outcome(StatusAction.KEEP_AWAKE), model.state.value.outcome)
        model.letSleep()
        advanceUntilIdle()
        assertEquals(Outcome(StatusAction.LET_SLEEP), model.state.value.outcome)
        assertEquals(listOf(AgentScripts.WAKE_LOCK, AgentScripts.WAKE_UNLOCK), phone.scripts)
    }

    @Test
    fun aWakeLockThatCannotBeChangedSaysWhy() = runTest {
        val phone = Phone()
        val model = model(phone)
        for ((failure, change) in listOf<Pair<Failure, () -> Unit>>(
            Failure(R.string.error_termux_failed, "no am") to { phone.answer = TermuxResult(1, "", "no am\n") },
            Failure(R.string.error_termux_silent) to { phone.answer = null },
            Failure(R.string.status_no_permission) to { phone.isPermitted = false },
            Failure(R.string.status_missing) to { phone.isInstalled = false },
        )) {
            change()
            model.letSleep()
            advanceUntilIdle()
            assertEquals(Outcome(StatusAction.LET_SLEEP, failure), model.state.value.outcome)
        }
    }

    @Test
    fun whileOffNothingIsSentToTermux() = runTest {
        val phone = Phone()
        val remembered = Remembered().apply { off.value = true }
        val model = model(phone, remembered)
        val watching = backgroundScope.launch { model.watch() }
        advanceTimeBy(7_000)
        assertEquals(emptyList<String>(), phone.scripts)
        assertEquals(true, model.state.value.off)
        watching.cancel()
    }

    @Test
    fun theWakeButtonsAreRememberedForTheNextStart() = runTest {
        val phone = Phone()
        val remembered = Remembered().apply { rememberWakeLock.value = true }
        val model = model(phone, remembered)
        model.letSleep()
        advanceUntilIdle()
        assertEquals(true, model.state.value.startsAsleep)
        model.keepAwake()
        advanceUntilIdle()
        assertEquals(false, model.state.value.startsAsleep)
    }

    @Test
    fun whatWasSaidGoesWhenTheAgentEnds() = runTest {
        val phone = Phone().apply { online = true }
        val model = model(phone)
        val watching = backgroundScope.launch { model.watch() }
        advanceTimeBy(1_000)
        model.keepAwake()
        advanceTimeBy(3_000)
        assertEquals(Outcome(StatusAction.KEEP_AWAKE), model.state.value.outcome)
        phone.online = false
        advanceTimeBy(3_000)
        assertNull(model.state.value.outcome)
        watching.cancel()
    }

    @Test
    fun theAgentIsStoppedAndStartedAgain() = runTest {
        val phone = Phone().apply { online = true }
        val remembered = Remembered()
        val model = model(phone, remembered)
        model.stopAgent()
        advanceUntilIdle()
        assertEquals(true, model.state.value.stopped)
        assertEquals(Outcome(StatusAction.STOP_AGENT), model.state.value.outcome)
        model.wakeAgent()
        advanceUntilIdle()
        assertEquals(false, model.state.value.stopped)
    }

    @Test
    fun theAgentIsWokenAndTheTestServerRemovedAgain() = runTest {
        val phone = Phone()
        val model = model(phone)
        model.wakeAgent()
        advanceUntilIdle()
        assertEquals("1", model.state.value.agent?.version)
        model.runTest()
        advanceUntilIdle()
        assertEquals(Outcome(StatusAction.TEST), model.state.value.test)
        assertEquals(listOf("create", "stop", "delete"), phone.calls)
    }
}
