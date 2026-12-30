package app.mobile.ui.status

import android.content.Intent
import android.provider.Settings
import android.text.format.DateUtils
import android.text.format.Formatter
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.core.net.toUri
import androidx.hilt.lifecycle.viewmodel.compose.hiltViewModel
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.repeatOnLifecycle
import app.mobile.R
import app.mobile.agent.Failure
import app.mobile.core.AgentScripts
import app.mobile.core.ChildProcessHelp
import app.mobile.core.Setup
import app.mobile.termux.Termux
import app.mobile.ui.common.Good
import app.mobile.ui.common.MainButton
import app.mobile.ui.common.Notice
import app.mobile.ui.common.OutlineButton
import app.mobile.ui.common.PartyCard
import app.mobile.ui.common.PartyPage
import app.mobile.ui.common.SectionTitle
import app.mobile.ui.common.copy
import app.mobile.ui.common.message
import app.mobile.ui.common.open
import app.mobile.ui.common.openLink
import app.mobile.ui.setup.copyAllowLineAndOpenTermux
import app.mobile.ui.setup.openDeveloperOptions
import app.mobile.ui.setup.openTermuxBatterySettings

@Composable
fun StatusScreen(onImages: () -> Unit, model: StatusViewModel = hiltViewModel()) {
    val state by model.state.collectAsStateWithLifecycle()
    val permission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { model.refresh() }
    val lifecycle = LocalLifecycleOwner.current
    LaunchedEffect(lifecycle) { lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) { model.watch() } }
    StatusContent(state, model, { permission.launch(Termux.PERMISSION) }, onImages)
}

@Composable
private fun StatusContent(state: StatusState, model: StatusViewModel, onAllow: () -> Unit, onImages: () -> Unit) {
    val context = LocalContext.current
    PartyPage(stringResource(R.string.status_title)) {
        if (state.loading) {
            Text(stringResource(R.string.status_checking))
            return@PartyPage
        }
        PowerCard(state, model::turnOff, model::turnOn)
        AgentCard(state, model::wakeAgent, model::stopAgent, model::reinstall)
        WakeCard(state, model::keepAwake, model::letSleep)
        Item(R.string.status_termux) {
            State(state.termuxInstalled, R.string.status_installed, R.string.status_missing)
            if (state.termuxInstalled) {
                Action(R.string.status_termux_open) {
                    context.packageManager.getLaunchIntentForPackage(Termux.PACKAGE)?.let { context.open(it) }
                }
            } else {
                Action(R.string.setup_termux_action) { context.openLink("https://f-droid.org/packages/com.termux/") }
            }
        }
        Item(R.string.status_permission) {
            State(state.permissionGranted, R.string.status_allowed, R.string.status_not_allowed)
            if (!state.permissionGranted) {
                Action(R.string.setup_permission_action, onClick = onAllow)
                // Android stops asking after the user said no twice.
                Action(R.string.setup_permission_settings) {
                    context.open(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, "package:${context.packageName}".toUri()))
                }
            }
        }
        Item(R.string.status_listens) {
            when (state.listening) {
                true -> Good(stringResource(R.string.status_listens_yes))
                false -> {
                    Notice(stringResource(R.string.status_listens_no), error = true)
                    Text(stringResource(R.string.setup_external_text), style = MaterialTheme.typography.bodyMedium)
                    Action(R.string.setup_external_copy) { context.copyAllowLineAndOpenTermux() }
                }
                null -> Notice(
                    stringResource(
                        if (state.termuxInstalled && state.permissionGranted) R.string.status_checking else R.string.status_listens_unknown,
                    ),
                )
            }
            Action(R.string.status_check, state.busy == null, model::check)
        }
        Item(R.string.status_battery) {
            State(state.batteryUnrestricted, R.string.status_battery_off, R.string.status_battery_on)
            if (state.termuxInstalled) {
                Action(
                    if (Setup.batteryIsInAppSettings(state.sdk)) R.string.setup_battery_action else R.string.setup_battery_action_list,
                ) { context.openTermuxBatterySettings(state.sdk) }
            }
        }
        val help = Setup.childProcessHelp(state.sdk)
        if (help != ChildProcessHelp.NOT_NEEDED) {
            Item(R.string.status_child) {
                State(state.childProcessesConfirmed, R.string.status_child_confirmed, R.string.status_child_unconfirmed)
                if (help == ChildProcessHelp.ADB) {
                    Text(stringResource(R.string.setup_child_text_adb), style = MaterialTheme.typography.bodyMedium)
                    Action(R.string.action_copy) { context.copy(AgentScripts.ADB_CHILD_PROCESSES) }
                } else {
                    Action(R.string.setup_child_action) { context.openDeveloperOptions() }
                }
                if (!state.childProcessesConfirmed) Action(R.string.setup_child_confirm, onClick = model::confirmChildProcesses)
            }
        }
        Item(R.string.status_test) {
            Text(stringResource(R.string.status_test_text), style = MaterialTheme.typography.bodyMedium)
            state.test?.let {
                if (it.failure == null) {
                    Good(stringResource(R.string.status_test_passed))
                } else {
                    Notice(stringResource(R.string.setup_test_failed), error = true)
                    Details(it.failure)
                }
            }
            Action(
                if (state.busy == StatusAction.TEST) R.string.setup_working else R.string.setup_test_action,
                state.busy == null && state.agent != null, model::runTest,
            )
        }
        Item(R.string.status_docker) {
            when (state.agent?.udocker) {
                true -> Good(stringResource(R.string.status_installed))
                false -> {
                    Notice(stringResource(R.string.status_missing))
                    Action(R.string.status_docker_open, onClick = onImages)
                }
                null -> Notice(stringResource(R.string.status_docker_unknown))
            }
        }
    }
}

@Composable
private fun PowerCard(state: StatusState, onOff: () -> Unit, onOn: () -> Unit) = Item(R.string.status_power) {
    var asking by rememberSaveable { mutableStateOf(false) }
    if (state.off) Notice(stringResource(R.string.power_off_title))
    Text(stringResource(if (state.off) R.string.power_off_text else R.string.status_power_text), style = MaterialTheme.typography.bodyMedium)
    state.outcome?.takeIf { it.action == StatusAction.TURN_OFF || it.action == StatusAction.TURN_ON }
        ?.failure?.let { Notice(it.message(), error = true) }
    if (state.off) {
        MainButton(
            stringResource(R.string.power_turn_on), onOn, Modifier.fillMaxWidth(), R.drawable.ic_play,
            busy = state.busy == StatusAction.TURN_ON,
        )
    } else {
        Action(
            if (state.busy == StatusAction.TURN_OFF) R.string.setup_working else R.string.power_turn_off,
            state.busy == null,
        ) { asking = true }
    }
    if (asking) {
        AlertDialog(
            onDismissRequest = { asking = false },
            title = { Text(stringResource(R.string.power_turn_off)) },
            text = { Text(stringResource(R.string.power_confirm)) },
            confirmButton = { TextButton({ asking = false; onOff() }) { Text(stringResource(R.string.power_turn_off)) } },
            dismissButton = { TextButton({ asking = false }) { Text(stringResource(R.string.action_cancel)) } },
        )
    }
}

@Composable
private fun AgentCard(state: StatusState, onWake: () -> Unit, onStop: () -> Unit, onReinstall: () -> Unit) = Item(R.string.status_agent) {
    val context = LocalContext.current
    val agent = state.agent
    var asking by rememberSaveable { mutableStateOf(false) }
    if (agent != null) {
        Good(stringResource(R.string.status_agent_running, agent.version))
        Text(
            stringResource(
                R.string.status_agent_details,
                DateUtils.formatElapsedTime(agent.uptimeSeconds),
                Formatter.formatShortFileSize(context, agent.diskFree),
                Formatter.formatShortFileSize(context, agent.diskTotal),
            ),
            style = MaterialTheme.typography.bodySmall,
        )
    } else if (state.stopped) {
        Notice(stringResource(R.string.agent_stopped_title))
        Text(stringResource(R.string.agent_stopped_text), style = MaterialTheme.typography.bodyMedium)
    } else {
        state.agentFailure?.let { Notice(it.message(), error = true) }
    }
    state.outcome?.takeIf { it.action == StatusAction.STOP_AGENT }?.failure?.let { Notice(it.message(), error = true) }
    Result(state, R.string.status_done_agent, StatusAction.WAKE_AGENT, StatusAction.REINSTALL)
    if (agent == null && !state.off) {
        MainButton(
            stringResource(if (state.stopped) R.string.agent_start else R.string.agent_wake), onWake, Modifier.fillMaxWidth(), R.drawable.ic_play,
            busy = state.busy == StatusAction.WAKE_AGENT,
        )
    }
    if (agent != null && !state.off) {
        Action(
            if (state.busy == StatusAction.STOP_AGENT) R.string.setup_working else R.string.agent_stop,
            state.busy == null,
        ) { asking = true }
    }
    if (asking) {
        AlertDialog(
            onDismissRequest = { asking = false },
            title = { Text(stringResource(R.string.agent_stop)) },
            text = { Text(stringResource(R.string.agent_stop_confirm)) },
            confirmButton = { TextButton({ asking = false; onStop() }) { Text(stringResource(R.string.agent_stop)) } },
            dismissButton = { TextButton({ asking = false }) { Text(stringResource(R.string.action_cancel)) } },
        )
    }
    Text(stringResource(R.string.status_reinstall_help), style = MaterialTheme.typography.bodySmall)
    Action(
        if (state.busy == StatusAction.REINSTALL) R.string.setup_working else R.string.status_reinstall,
        state.busy == null && !state.off, onReinstall,
    )
}

@Composable
private fun WakeCard(state: StatusState, onLock: () -> Unit, onUnlock: () -> Unit) = Item(R.string.status_wake) {
    Text(stringResource(R.string.status_wake_text), style = MaterialTheme.typography.bodyMedium)
    Result(state, R.string.status_wake_locked, StatusAction.KEEP_AWAKE)
    Result(state, R.string.status_wake_unlocked, StatusAction.LET_SLEEP)
    if (state.startsAsleep) Notice(stringResource(R.string.status_wake_remembered))
    Action(R.string.status_wake_lock, state.busy == null && !state.off, onLock)
    // Without the agent, the lock is all that keeps Termux and the servers alive.
    val needed = state.stopped && state.agent == null
    if (needed) Text(stringResource(R.string.status_wake_stopped), style = MaterialTheme.typography.bodySmall)
    Action(R.string.status_wake_unlock, state.busy == null && !state.off && !needed, onUnlock)
}

@Composable
private fun Item(title: Int, content: @Composable ColumnScope.() -> Unit) = PartyCard {
    SectionTitle(stringResource(title))
    content()
}

@Composable
private fun State(good: Boolean, yes: Int, no: Int) =
    if (good) Good(stringResource(yes)) else Notice(stringResource(no), error = true)

@Composable
private fun Result(state: StatusState, done: Int, vararg actions: StatusAction) {
    val outcome = state.outcome?.takeIf { it.action in actions } ?: return
    val failure = outcome.failure
    if (failure == null) Good(stringResource(done)) else Notice(failure.message(), error = true)
}

@Composable
private fun Details(failure: Failure) =
    Text(stringResource(R.string.setup_details, failure.message()), style = MaterialTheme.typography.bodySmall)

@Composable
private fun Action(text: Int, enabled: Boolean = true, onClick: () -> Unit) =
    OutlineButton(stringResource(text), onClick, Modifier.fillMaxWidth(), enabled = enabled)
