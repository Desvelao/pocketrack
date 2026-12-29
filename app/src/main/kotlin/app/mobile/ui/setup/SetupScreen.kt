package app.mobile.ui.setup

import android.content.Intent
import android.os.Build
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import androidx.core.net.toUri
import androidx.hilt.lifecycle.viewmodel.compose.hiltViewModel
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.LifecycleResumeEffect
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import app.mobile.R
import app.mobile.agent.AgentClient
import app.mobile.agent.AgentInstaller
import app.mobile.agent.Failure
import app.mobile.agent.Installer
import app.mobile.agent.SetupApi
import app.mobile.agent.failure
import app.mobile.core.AgentScripts
import app.mobile.core.ChildProcessHelp
import app.mobile.core.ServerState
import app.mobile.core.Setup
import app.mobile.core.SetupFacts
import app.mobile.core.SetupStep
import app.mobile.core.TestServer
import app.mobile.data.AppSettings
import app.mobile.data.SetupSettings
import app.mobile.termux.Termux
import app.mobile.termux.TermuxApi
import app.mobile.ui.common.IconText
import app.mobile.ui.common.MainButton
import app.mobile.ui.common.Notice
import app.mobile.ui.common.OutlineButton
import app.mobile.ui.common.PartyCard
import app.mobile.ui.common.PartyPage
import app.mobile.ui.common.copy
import app.mobile.ui.common.message
import app.mobile.ui.common.open
import app.mobile.ui.common.openLink
import app.mobile.ui.theme.Party
import dagger.hilt.android.lifecycle.HiltViewModel
import java.io.IOException
import javax.inject.Inject
import kotlin.time.Duration.Companion.seconds
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

enum class SetupError(val text: Int) {
    PERMISSION(R.string.setup_permission_denied),
    EXTERNAL_APPS(R.string.setup_external_failed),
    AGENT(R.string.setup_agent_failed),
    UNSUPPORTED(R.string.setup_agent_unsupported),
    TEST(R.string.setup_test_failed),
    BATTERY(R.string.setup_battery_failed),
}

data class SetupState(
    val facts: SetupFacts = SetupFacts(Build.VERSION.SDK_INT),
    val loading: Boolean = true,
    val busy: Boolean = false,
    /** False if this phone cannot run the agent, which is better said before the first step. */
    val supported: Boolean = true,
    val error: SetupError? = null,
    val details: Failure? = null,
)

@HiltViewModel
class SetupViewModel internal constructor(
    private val termux: TermuxApi,
    private val installer: Installer,
    private val client: SetupApi,
    private val settings: SetupSettings,
) : ViewModel() {
    @Inject constructor(termux: Termux, installer: AgentInstaller, client: AgentClient, settings: AppSettings) :
        this(termux as TermuxApi, installer as Installer, client as SetupApi, settings as SetupSettings)

    private val _state = MutableStateFlow(SetupState())
    val state = _state.asStateFlow()
    private var lineCopied = false

    /** Looks at the phone again. Called whenever the user comes back to the app. */
    fun refresh() {
        if (lineCopied) check(asked = false) else viewModelScope.launch { look() }
    }

    /** The user goes to Termux now; the next [refresh] finds out if it worked. */
    fun lineCopied() { lineCopied = true }

    private suspend fun look() {
        val status = installer.statusOrNull()
        val confirmed = settings.childProcessesConfirmed.first()
        val skipped = settings.batterySkipped.first()
        val unrestricted = termux.isBatteryUnrestricted
        _state.update {
            it.copy(
                loading = false,
                supported = installer.isSupported,
                error = it.error.takeUnless { e -> e == SetupError.BATTERY && unrestricted },
                facts = it.facts.copy(
                    termuxInstalled = termux.isInstalled,
                    permissionGranted = termux.isPermitted,
                    agentOnline = status != null,
                    batteryUnrestricted = unrestricted,
                    batterySkipped = skipped,
                    childProcessesConfirmed = confirmed,
                ),
            )
        }
    }

    fun permissionAnswered(granted: Boolean) {
        _state.update { it.copy(error = if (granted) null else SetupError.PERMISSION, details = null) }
        refresh()
    }

    /** [asked] if the user pressed the button, so that a step that is still not done is said. */
    fun check(asked: Boolean = true) = work {
        lineCopied = false
        look()
        val now = _state.value
        if (asked && Setup.current(now.facts) == SetupStep.BATTERY) return@work SetupError.BATTERY to null
        if (Setup.current(now.facts) != SetupStep.EXTERNAL_APPS) return@work null
        val answer = termux.run(AgentScripts.probe, 10.seconds)
        if (answer?.output?.trim() == AgentScripts.PROBE_REPLY) {
            _state.update { it.copy(facts = it.facts.copy(externalAppsAllowed = true)) }
            null
        } else {
            SetupError.EXTERNAL_APPS to null
        }
    }

    fun installAgent() = work {
        try {
            installer.install()
            look()
            null
        } catch (e: AgentInstaller.Unsupported) {
            SetupError.UNSUPPORTED to null
        } catch (e: IOException) {
            SetupError.AGENT to e.failure()
        }
    }

    fun confirmChildProcesses() = work { settings.setChildProcessesConfirmed(); look(); null }

    fun skipBattery() = work { settings.setBatterySkipped(); look(); null }

    fun runTest() = work {
        try {
            removeTest() // from a test that was interrupted
            client.create(TestServer.MANIFEST)
            client.start(TestServer.ID)
            // The agent only says "running" after the server answered over the network.
            repeat(40) {
                if (client.server(TestServer.ID).state == ServerState.RUNNING) {
                    settings.setSetupDone()
                    _state.update { it.copy(facts = it.facts.copy(testPassed = true)) }
                    return@work null
                }
                delay(500)
            }
            SetupError.TEST to Failure(reason = client.logs(TestServer.ID).takeLast(300))
        } catch (e: IOException) {
            SetupError.TEST to e.failure()
        } finally {
            withContext(NonCancellable) { runCatching { removeTest() } }
        }
    }

    private suspend fun removeTest() {
        if (client.servers().none { it.id == TestServer.ID }) return
        client.stop(TestServer.ID)
        repeat(50) {
            if (client.server(TestServer.ID).state.canEdit) return client.delete(TestServer.ID)
            delay(300)
        }
    }

    private fun work(step: suspend () -> Pair<SetupError, Failure?>?) {
        if (_state.value.busy) return
        _state.update { it.copy(busy = true, error = null, details = null) }
        viewModelScope.launch {
            val problem = step()
            _state.update { it.copy(busy = false, error = problem?.first, details = problem?.second?.takeUnless { it.text == 0 && it.reason.isBlank() }) }
        }
    }
}

@Composable
fun SetupScreen(onFinish: () -> Unit, onBack: (() -> Unit)?, model: SetupViewModel = hiltViewModel()) {
    val state by model.state.collectAsStateWithLifecycle()
    val context = LocalContext.current
    val permission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission(), model::permissionAnswered)
    LifecycleResumeEffect(Unit) { model.refresh(); onPauseOrDispose {} }
    if (state.loading) return PartyPage(stringResource(R.string.setup_title), stringResource(R.string.setup_working), onBack) {}
    SetupContent(state, onBack, { model.check() }, model::confirmChildProcesses, model::skipBattery, onFinish) { step ->
        when (step) {
            SetupStep.TERMUX -> context.openLink("https://f-droid.org/packages/com.termux/")
            SetupStep.PERMISSION -> permission.launch(Termux.PERMISSION)
            SetupStep.EXTERNAL_APPS -> {
                context.copy(AgentScripts.ALLOW_EXTERNAL_APPS)
                model.lineCopied()
                context.packageManager.getLaunchIntentForPackage(Termux.PACKAGE)?.let(context::open)
            }
            SetupStep.AGENT -> model.installAgent()
            SetupStep.BATTERY -> context.open(
                if (Setup.batteryIsInAppSettings(state.facts.sdk)) {
                    Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, "package:${Termux.PACKAGE}".toUri())
                } else {
                    Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS)
                },
            )
            SetupStep.CHILD_PROCESSES -> context.open(Intent(Settings.ACTION_APPLICATION_DEVELOPMENT_SETTINGS))
            SetupStep.TEST -> model.runTest()
        }
    }
}

private val SetupStep.title: Int
    get() = when (this) {
        SetupStep.TERMUX -> R.string.setup_termux
        SetupStep.PERMISSION -> R.string.setup_permission
        SetupStep.EXTERNAL_APPS -> R.string.setup_external
        SetupStep.AGENT -> R.string.setup_agent
        SetupStep.BATTERY -> R.string.setup_battery
        SetupStep.CHILD_PROCESSES -> R.string.setup_child
        SetupStep.TEST -> R.string.setup_test
    }

@Composable
fun SetupContent(
    state: SetupState,
    onBack: (() -> Unit)?,
    onCheck: () -> Unit,
    onConfirm: () -> Unit,
    onSkipBattery: () -> Unit,
    onFinish: () -> Unit,
    onAct: (SetupStep) -> Unit,
) {
    val steps = SetupStep.entries
    val current = Setup.current(state.facts)
    if (current == null) {
        PartyPage(stringResource(R.string.setup_done_title), stringResource(R.string.setup_done_text), onBack) {
            DoneSteps(steps, state.facts)
            MainButton(stringResource(R.string.setup_finish), onFinish, icon = R.drawable.ic_check)
        }
        return
    }
    val number = current.ordinal + 1
    PartyPage(
        stringResource(R.string.setup_title), stringResource(R.string.setup_progress, number, steps.size), onBack,
        headerContent = {
            Row(Modifier.fillMaxWidth().clearAndSetSemantics {}, Arrangement.spacedBy(6.dp)) {
                steps.forEach {
                    val color = if (it.ordinal < number) MaterialTheme.colorScheme.tertiary else Party.headerTrack
                    Box(Modifier.weight(1f).height(10.dp).clip(CircleShape).background(color))
                }
            }
        },
    ) {
        if (!state.supported) Notice(stringResource(R.string.setup_agent_unsupported), error = true)
        if (current == SetupStep.TERMUX) Text(stringResource(R.string.setup_intro), style = MaterialTheme.typography.bodyLarge)
        DoneSteps(steps.take(current.ordinal), state.facts)
        PartyCard { StepCard(current, state, onAct, onConfirm, onSkipBattery) }
        steps.getOrNull(number)?.let {
            Text(
                stringResource(R.string.setup_next, stringResource(it.title)),
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                style = MaterialTheme.typography.labelLarge,
            )
        }
        val confirmable = current == SetupStep.CHILD_PROCESSES
        if (current != SetupStep.AGENT && current != SetupStep.TEST && !confirmable) {
            OutlineButton(stringResource(R.string.setup_check), onCheck, Modifier.fillMaxWidth(), enabled = !state.busy)
        }
    }
}

@Composable
private fun DoneSteps(steps: List<SetupStep>, facts: SetupFacts) = steps.forEach { step ->
    if (step == SetupStep.BATTERY && !facts.batteryUnrestricted) return@forEach Notice(stringResource(R.string.setup_battery_skipped))
    val title = stringResource(step.title)
    val spoken = stringResource(R.string.setup_done_mark, title)
    IconText(R.drawable.ic_check, title, Modifier.clearAndSetSemantics { contentDescription = spoken }, MaterialTheme.colorScheme.secondary)
}

@Composable
private fun StepCard(
    step: SetupStep,
    state: SetupState,
    onAct: (SetupStep) -> Unit,
    onConfirm: () -> Unit,
    onSkipBattery: () -> Unit,
) {
    val context = LocalContext.current
    val adb = Setup.childProcessHelp(state.facts.sdk) == ChildProcessHelp.ADB
    Text(stringResource(step.title), style = MaterialTheme.typography.headlineSmall)
    val text = when (step) {
        SetupStep.TERMUX -> R.string.setup_termux_text
        SetupStep.PERMISSION -> R.string.setup_permission_text
        SetupStep.EXTERNAL_APPS -> R.string.setup_external_text
        SetupStep.AGENT -> R.string.setup_agent_text
        SetupStep.BATTERY ->
            if (Setup.batteryIsInAppSettings(state.facts.sdk)) R.string.setup_battery_text else R.string.setup_battery_text_list
        SetupStep.CHILD_PROCESSES -> if (adb) R.string.setup_child_text_adb else R.string.setup_child_text_options
        SetupStep.TEST -> R.string.setup_test_text
    }
    Text(stringResource(text), style = MaterialTheme.typography.bodyLarge)
    val command = when {
        step == SetupStep.EXTERNAL_APPS -> AgentScripts.ALLOW_EXTERNAL_APPS
        step == SetupStep.CHILD_PROCESSES && adb -> AgentScripts.ADB_CHILD_PROCESSES
        else -> null
    }
    if (command != null) {
        SelectionContainer {
            Text(command, style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace))
        }
    }
    state.error?.let { Notice(stringResource(it.text), error = true) }
    state.details?.let { Text(stringResource(R.string.setup_details, it.message()), style = MaterialTheme.typography.bodySmall) }
    val action = when (step) {
        SetupStep.TERMUX -> R.string.setup_termux_action
        SetupStep.PERMISSION -> R.string.setup_permission_action
        SetupStep.EXTERNAL_APPS -> R.string.setup_external_copy
        SetupStep.AGENT -> R.string.setup_agent_action
        SetupStep.BATTERY ->
            if (Setup.batteryIsInAppSettings(state.facts.sdk)) R.string.setup_battery_action else R.string.setup_battery_action_list
        SetupStep.CHILD_PROCESSES -> if (adb) R.string.action_copy else R.string.setup_child_action
        SetupStep.TEST -> R.string.setup_test_action
    }
    val busyText = if (state.busy) R.string.setup_working else action
    MainButton(
        stringResource(busyText),
        { if (step == SetupStep.CHILD_PROCESSES && adb) context.copy(AgentScripts.ADB_CHILD_PROCESSES) else onAct(step) },
        busy = state.busy,
    )
    if (step == SetupStep.PERMISSION && state.error == SetupError.PERMISSION) {
        OutlineButton(stringResource(R.string.setup_permission_settings), {
            context.open(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, "package:${context.packageName}".toUri()))
        }, Modifier.fillMaxWidth())
    }
    if (step == SetupStep.BATTERY && state.error == SetupError.BATTERY) {
        OutlineButton(stringResource(R.string.setup_battery_skip), onSkipBattery, Modifier.fillMaxWidth())
    }
    if (step == SetupStep.CHILD_PROCESSES) {
        OutlineButton(stringResource(R.string.setup_child_confirm), onConfirm, Modifier.fillMaxWidth(), R.drawable.ic_check)
    }
}
