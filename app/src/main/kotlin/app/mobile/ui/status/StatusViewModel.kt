package app.mobile.ui.status

import android.os.Build
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import app.mobile.R
import app.mobile.agent.AgentClient
import app.mobile.agent.AgentInstaller
import app.mobile.agent.Failure
import app.mobile.agent.Installer
import app.mobile.agent.Power
import app.mobile.agent.SetupApi
import app.mobile.agent.failure
import app.mobile.agent.testRun
import app.mobile.core.AgentScripts
import app.mobile.core.AgentStatus
import app.mobile.data.AppSettings
import app.mobile.data.PowerSettings
import app.mobile.data.SetupSettings
import app.mobile.data.wakeLockWanted
import app.mobile.termux.Termux
import app.mobile.termux.TermuxApi
import dagger.hilt.android.lifecycle.HiltViewModel
import java.io.IOException
import javax.inject.Inject
import kotlin.time.Duration.Companion.seconds
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

/** What the user can have done on the status screen. */
enum class StatusAction { WAKE_AGENT, STOP_AGENT, REINSTALL, CHECK, TEST, KEEP_AWAKE, LET_SLEEP, TURN_OFF, TURN_ON }

/** How the last action ended: [failure] is null if it worked. */
data class Outcome(val action: StatusAction, val failure: Failure? = null)

data class StatusState(
    val sdk: Int = Build.VERSION.SDK_INT,
    val loading: Boolean = true,
    val termuxInstalled: Boolean = false,
    val permissionGranted: Boolean = false,
    /** Null if it was not asked, or cannot be. */
    val listening: Boolean? = null,
    /** Null if the agent does not answer; [agentFailure] says why. */
    val agent: AgentStatus? = null,
    val agentFailure: Failure? = null,
    val batteryUnrestricted: Boolean = false,
    val childProcessesConfirmed: Boolean = false,
    /** The user turned everything off. */
    val off: Boolean = false,
    /** The user stopped the agent alone. */
    val stopped: Boolean = false,
    /** The agent will start without the wake lock, because of the setting and "Let sleep". */
    val startsAsleep: Boolean = false,
    /** The action that runs now. Only one runs at a time. */
    val busy: StatusAction? = null,
    val outcome: Outcome? = null,
    /** How the last test of this session ended. */
    val test: Outcome? = null,
)

@HiltViewModel
class StatusViewModel internal constructor(
    private val termux: TermuxApi,
    private val installer: Installer,
    private val client: SetupApi,
    private val settings: SetupSettings,
    private val remembered: PowerSettings,
    private val power: Power,
) : ViewModel() {
    @Inject constructor(termux: Termux, installer: AgentInstaller, client: AgentClient, settings: AppSettings, power: Power) :
        this(termux as TermuxApi, installer as Installer, client as SetupApi, settings, settings, power)

    private val _state = MutableStateFlow(StatusState())
    val state = _state.asStateFlow()

    /** Looks at the phone again and again, for as long as the screen is visible. */
    suspend fun watch() {
        _state.update { it.copy(listening = null) } // the user may have changed it in Termux
        while (true) {
            look()
            val now = _state.value
            // While something else runs, Termux may be busy and stay silent.
            // While off, nothing is sent to Termux: a command would start it.
            if (now.listening == null && now.busy == null && !now.off) probe()
            delay(3_000)
        }
    }

    private suspend fun look() {
        var status: AgentStatus? = null
        var failure: Failure? = null
        try {
            status = client.status()
        } catch (e: IOException) {
            failure = e.failure()
        }
        val confirmed = settings.childProcessesConfirmed.first()
        val off = remembered.off.first()
        val stopped = remembered.agentStopped.first()
        val asleep = !remembered.wakeLockWanted()
        _state.update {
            val installed = termux.isInstalled
            val permitted = termux.isPermitted
            it.copy(
                loading = false,
                termuxInstalled = installed,
                permissionGranted = permitted,
                listening = when {
                    status != null -> true // the agent runs in Termux, so it was listening
                    !installed || !permitted || it.agent != null -> null // ask again
                    else -> it.listening
                },
                agent = status,
                // What was said before the agent ended is not true any more: its Termux may have lost the wake lock.
                outcome = it.outcome.takeUnless { _ -> it.agent != null && status == null },
                agentFailure = failure,
                batteryUnrestricted = termux.isBatteryUnrestricted,
                childProcessesConfirmed = confirmed,
                off = off,
                stopped = stopped,
                startsAsleep = asleep,
            )
        }
    }

    private suspend fun probe() {
        if (!termux.isInstalled || !termux.isPermitted) return
        val answer = termux.run(AgentScripts.probe, 10.seconds)
        _state.update { it.copy(listening = it.agent != null || answer?.output?.trim() == AgentScripts.PROBE_REPLY) }
    }

    /** Looks again after the user answered Android. */
    fun refresh() {
        viewModelScope.launch { look() }
    }

    fun wakeAgent() = act(StatusAction.WAKE_AGENT) { power.startAgent() }

    fun stopAgent() = act(StatusAction.STOP_AGENT) { power.stopAgent() }

    fun reinstall() = act(StatusAction.REINSTALL) { agent { installer.install() } }

    fun check() = act(StatusAction.CHECK) {
        _state.update { it.copy(listening = null) }
        look()
        probe()
        null
    }

    fun runTest() = act(StatusAction.TEST) { client.testRun() }

    fun keepAwake() = act(StatusAction.KEEP_AWAKE) {
        send(AgentScripts.WAKE_LOCK).also { if (it == null) remembered.setLetSleep(false) }
    }

    fun letSleep() = act(StatusAction.LET_SLEEP) {
        send(AgentScripts.WAKE_UNLOCK).also { if (it == null) remembered.setLetSleep(true) }
    }

    fun turnOff() = act(StatusAction.TURN_OFF) { power.turnOff() }

    fun turnOn() = act(StatusAction.TURN_ON) { power.turnOn() }

    fun confirmChildProcesses() {
        viewModelScope.launch { settings.setChildProcessesConfirmed(); look() }
    }

    private suspend fun agent(start: suspend () -> Unit): Failure? = try {
        start()
        null
    } catch (e: IOException) {
        e.failure()
    }

    private suspend fun send(script: String): Failure? {
        if (!termux.isInstalled) return Failure(R.string.status_missing)
        if (!termux.isPermitted) return Failure(R.string.status_no_permission)
        val result = termux.run(script, 10.seconds) ?: return Failure(R.string.error_termux_silent)
        if (result.ok) return null
        return Failure(R.string.error_termux_failed, result.error.ifBlank { result.output }.trim().ifBlank { "code ${result.exitCode}" })
    }

    private fun act(action: StatusAction, work: suspend () -> Failure?) {
        if (_state.value.busy != null) return
        _state.update { it.copy(busy = action, outcome = null) }
        viewModelScope.launch {
            val outcome = Outcome(action, work())
            if (action != StatusAction.CHECK) look()
            _state.update {
                it.copy(busy = null, outcome = outcome, test = if (action == StatusAction.TEST) outcome else it.test)
            }
        }
    }
}
