package app.mobile.ui.servers

import android.text.format.Formatter
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.FilledIconButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.hilt.lifecycle.viewmodel.compose.hiltViewModel
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import app.mobile.R
import app.mobile.agent.AgentClient
import app.mobile.agent.Failure
import app.mobile.agent.Power
import app.mobile.agent.failure
import app.mobile.data.AppSettings
import app.mobile.core.AgentStatus
import app.mobile.core.PhoneHealth
import app.mobile.core.Server
import app.mobile.core.ServerState
import app.mobile.core.TestServer
import app.mobile.core.localLink
import app.mobile.core.opensInBrowser
import app.mobile.hosting.PhoneMonitor
import app.mobile.ui.common.MainButton
import app.mobile.ui.common.Notice
import app.mobile.ui.common.OutlineButton
import app.mobile.ui.common.PartyCard
import app.mobile.ui.common.PartyPage
import app.mobile.ui.common.PhoneStatus
import app.mobile.ui.common.SectionTitle
import app.mobile.ui.common.StateLine
import app.mobile.ui.common.message
import app.mobile.ui.common.openLink
import app.mobile.ui.theme.Party
import dagger.hilt.android.lifecycle.HiltViewModel
import java.io.IOException
import javax.inject.Inject
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.flow
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.launch

data class ServersState(
    val loading: Boolean = true,
    val status: AgentStatus? = null,
    val servers: List<Server> = emptyList(),
    val waking: Boolean = false,
    /** The user turned everything off. */
    val off: Boolean = false,
    val stopped: Boolean = false,
    val phone: PhoneHealth? = null,
    val error: Failure? = null,
)

@HiltViewModel
class ServersViewModel @Inject constructor(
    private val client: AgentClient,
    private val power: Power,
    private val settings: AppSettings,
    monitor: PhoneMonitor,
) : ViewModel() {
    private val waking = MutableStateFlow(false)
    private val error = MutableStateFlow<Failure?>(null)
    private var tried = false

    private val polled = flow {
        while (true) {
            val state = try {
                val status = client.status()
                // Also brings a newer agent into Termux after this app was updated.
                if (!tried && !settings.off.first() && !settings.agentStopped.first()) wake()
                ServersState(loading = false, status = status, servers = client.servers().filter { it.id != TestServer.ID })
            } catch (_: IOException) {
                if (!tried && !settings.off.first() && !settings.agentStopped.first()) wake()
                ServersState(loading = false)
            }
            emit(state)
            delay(1_500)
        }
    }

    private val chosen = combine(settings.off, settings.agentStopped, ::Pair)

    val state = combine(polled, waking, error, monitor.health, chosen) { s, w, e, p, (off, stopped) ->
        s.copy(waking = w, error = e, phone = p, off = off, stopped = stopped)
    }
        .stateIn(viewModelScope, SharingStarted.WhileSubscribed(), ServersState())

    fun wake() {
        tried = true
        if (!waking.compareAndSet(expect = false, update = true)) return
        viewModelScope.launch {
            error.value = if (settings.off.first()) power.turnOn() else power.startAgent()
            waking.value = false
        }
    }

    fun start(id: String) = act { client.start(id) }
    fun stop(id: String) = act { client.stop(id) }

    private fun act(call: suspend () -> Unit) {
        viewModelScope.launch { error.value = try { call(); null } catch (e: IOException) { e.failure() } }
    }
}

@Composable
fun ServersScreen(onOpen: (String) -> Unit, onAdd: () -> Unit, model: ServersViewModel = hiltViewModel()) {
    val state by model.state.collectAsStateWithLifecycle()
    ServersContent(state, onOpen, onAdd, model::start, model::stop, model::wake)
}

@Composable
fun ServersContent(
    state: ServersState,
    onOpen: (String) -> Unit,
    onAdd: () -> Unit,
    onStart: (String) -> Unit,
    onStop: (String) -> Unit,
    onWake: () -> Unit,
) {
    val context = LocalContext.current
    val on = state.servers.filter { it.state.isOn }
    val offline = state.status == null
    val offlineTitle = when {
        state.off -> R.string.power_off_title
        state.stopped -> R.string.agent_stopped_title
        else -> R.string.agent_offline_title
    }
    val offlineText = when {
        state.off -> R.string.power_off_text
        state.stopped -> R.string.agent_stopped_text
        else -> R.string.agent_offline_text
    }
    val offlineAction = when {
        state.off -> R.string.power_turn_on
        state.stopped -> R.string.agent_start
        else -> R.string.agent_wake
    }
    val title = when {
        state.loading -> stringResource(R.string.nav_servers)
        offline -> stringResource(offlineTitle)
        state.servers.isEmpty() -> stringResource(R.string.servers_title_empty)
        on.isEmpty() -> stringResource(R.string.servers_title_off)
        on.size == 1 -> stringResource(R.string.servers_title_on, on[0].name)
        else -> pluralStringResource(R.plurals.servers_title_many, on.size, on.size)
    }
    val subtitle = when {
        state.loading || state.waking && offline -> stringResource(R.string.agent_connecting)
        offline -> null
        state.servers.isEmpty() -> stringResource(R.string.servers_subtitle_empty)
        on.isEmpty() -> stringResource(R.string.servers_subtitle_off)
        on.size == 1 -> stringResource(on[0].state.labelForHeader)
        else -> null
    }
    PartyPage(title, subtitle, headerContent = {
        val one = on.singleOrNull()
        when {
            state.loading -> LinearProgressIndicator(Modifier.fillMaxWidth(), Party.onHeader, Party.headerTrack)
            offline -> MainButton(stringResource(offlineAction), onWake, icon = R.drawable.ic_play, busy = state.waking)
            state.servers.isEmpty() -> MainButton(stringResource(R.string.servers_add), onAdd, icon = R.drawable.ic_plus)
            one != null -> {
                if (one.state == ServerState.RUNNING && one.opensInBrowser) {
                    MainButton(
                        stringResource(R.string.action_open),
                        { context.openLink(one.localLink) },
                        icon = R.drawable.ic_open,
                    )
                }
                OutlineButton(
                    stringResource(R.string.action_stop), { onStop(one.id) }, Modifier.fillMaxWidth(),
                    R.drawable.ic_stop, Party.onHeader,
                )
            }
        }
    }) {
        state.error?.let { Notice(it.message(), error = true) }
        if (offline) {
            if (!state.loading) PartyCard { Text(stringResource(offlineText), style = MaterialTheme.typography.bodyLarge) }
            return@PartyPage
        }
        if (state.servers.isNotEmpty()) {
            SectionTitle(stringResource(R.string.servers_list))
            state.servers.forEach { ServerRow(it, onOpen, onStart, onStop) }
            OutlineButton(stringResource(R.string.servers_add), onAdd, Modifier.fillMaxWidth(), R.drawable.ic_plus)
        }
        PhoneStatus(state.phone)
        Text(
            stringResource(R.string.servers_disk, Formatter.formatShortFileSize(context, state.status.diskFree)),
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            style = MaterialTheme.typography.bodySmall,
        )
    }
}

private val ServerState.labelForHeader: Int
    get() = when (this) {
        ServerState.RUNNING -> R.string.state_running
        ServerState.UNHEALTHY -> R.string.state_unhealthy
        ServerState.RESTARTING -> R.string.state_restarting
        ServerState.INSTALLING -> R.string.state_installing
        else -> R.string.state_starting
    }

@Composable
private fun ServerRow(server: Server, onOpen: (String) -> Unit, onStart: (String) -> Unit, onStop: (String) -> Unit) {
    Surface(shape = MaterialTheme.shapes.large, color = MaterialTheme.colorScheme.surfaceContainer) {
        Row(
            Modifier.fillMaxWidth().clickable { onOpen(server.id) }.padding(20.dp, 14.dp, 14.dp, 14.dp),
            Arrangement.spacedBy(12.dp),
            Alignment.CenterVertically,
        ) {
            Column(Modifier.weight(1f), Arrangement.spacedBy(2.dp)) {
                Text(server.name, style = MaterialTheme.typography.titleMedium)
                StateLine(server.state)
            }
            val stopping = server.state.isOn
            FilledIconButton(
                { if (stopping) onStop(server.id) else onStart(server.id) },
                Modifier.size(56.dp),
                enabled = stopping || server.state.canStart,
                colors = IconButtonDefaults.filledIconButtonColors(
                    MaterialTheme.colorScheme.primary, MaterialTheme.colorScheme.onPrimary,
                ),
            ) {
                Icon(
                    painterResource(if (stopping) R.drawable.ic_stop else R.drawable.ic_play),
                    stringResource(if (stopping) R.string.stop_named else R.string.start_named, server.name),
                )
            }
        }
    }
}
