package app.mobile.ui.servers

import android.text.format.Formatter
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.FilterChip
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.Icon
import androidx.compose.ui.res.painterResource
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import androidx.hilt.lifecycle.viewmodel.compose.hiltViewModel
import androidx.lifecycle.SavedStateHandle
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import app.mobile.R
import app.mobile.agent.AgentClient
import app.mobile.agent.AgentRefused
import app.mobile.agent.Failure
import app.mobile.agent.failure
import app.mobile.core.Server
import app.mobile.core.ServerState
import app.mobile.core.Service
import app.mobile.core.localLink
import app.mobile.core.opensInBrowser
import app.mobile.ui.common.AgentOffline
import app.mobile.ui.common.MainButton
import app.mobile.ui.common.Notice
import app.mobile.ui.common.OutlineButton
import app.mobile.ui.common.PartyCard
import app.mobile.ui.common.PartyPage
import app.mobile.ui.common.ProtocolNotice
import app.mobile.ui.common.SectionTitle
import app.mobile.ui.common.StateLine
import app.mobile.ui.common.copy
import app.mobile.ui.common.label
import app.mobile.ui.common.message
import app.mobile.ui.common.openLink
import app.mobile.ui.theme.Party
import dagger.hilt.android.lifecycle.HiltViewModel
import java.io.IOException
import java.time.Duration
import java.time.Instant
import javax.inject.Inject
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.drop
import kotlinx.coroutines.flow.flatMapLatest
import kotlinx.coroutines.flow.flow
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.launch

data class DetailState(
    val server: Server? = null,
    val log: String = "",
    /** The service whose log is shown. Null for the main one. */
    val service: String? = null,
    val uptime: Duration? = null,
    val missing: Boolean = false,
    val offline: Boolean = false,
    val removed: Boolean = false,
    val error: Failure? = null,
)

@OptIn(ExperimentalCoroutinesApi::class)
@HiltViewModel
class ServerDetailViewModel @Inject constructor(saved: SavedStateHandle, private val client: AgentClient) : ViewModel() {
    private val id: String = checkNotNull(saved["id"])
    private val removed = MutableStateFlow(false)
    private val error = MutableStateFlow<Failure?>(null)

    private val service = MutableStateFlow<String?>(null)

    private val polled = service.flatMapLatest { name -> poll(name) }

    private fun poll(service: String?) = flow {
        var last = DetailState()
        while (true) {
            last = try {
                val server = client.server(id)
                val uptime = server.startedAt?.let { Duration.between(Instant.parse(it), Instant.now()) }
                DetailState(server, client.logs(id, service), service, uptime?.coerceAtLeast(Duration.ZERO))
            } catch (e: AgentRefused) {
                if (e.code == 404) DetailState(missing = true) else last.copy(offline = true)
            } catch (_: IOException) {
                last.copy(offline = true)
            }
            emit(last)
            delay(1_500)
        }
    }

    val state = combine(polled, removed, error) { s, gone, e ->
        s.copy(removed = gone, error = e)
    }.stateIn(viewModelScope, SharingStarted.WhileSubscribed(), DetailState())

    fun showLog(name: String) { service.value = name }
    fun start() = act { client.start(id) }
    fun stop() = act { client.stop(id) }
    fun remove() = act { client.delete(id); removed.value = true }

    fun restart() = act { client.restart(id) }

    private fun act(call: suspend () -> Unit) {
        viewModelScope.launch { error.value = try { call(); null } catch (e: IOException) { e.failure() } }
    }
}

@Composable
fun ServerDetailScreen(
    onBack: () -> Unit,
    onEdit: (compose: Boolean) -> Unit,
    onHost: () -> Unit,
    onImages: () -> Unit,
    model: ServerDetailViewModel = hiltViewModel(),
) {
    val state by model.state.collectAsStateWithLifecycle()
    LaunchedEffect(state.removed) { if (state.removed) onBack() }
    DetailContent(state, onBack, onEdit, onHost, onImages, model::showLog, model::start, model::stop, model::restart, model::remove) { SaveCards(it) }
}

@Composable
fun DetailContent(
    state: DetailState,
    onBack: () -> Unit,
    onEdit: (compose: Boolean) -> Unit,
    onHost: () -> Unit,
    onImages: () -> Unit,
    onLog: (String) -> Unit,
    onStart: () -> Unit,
    onStop: () -> Unit,
    onRestart: () -> Unit,
    onRemove: () -> Unit,
    extra: @Composable ColumnScope.(Server) -> Unit = {},
) {
    val context = LocalContext.current
    val server = state.server
    var asking by rememberSaveable { mutableStateOf(false) }
    val subtitle = when {
        state.offline -> stringResource(R.string.error_agent)
        server != null -> stringResource(server.state.label)
        else -> null
    }
    PartyPage(server?.name ?: stringResource(R.string.nav_servers), subtitle, onBack, headerContent = {
        if (server == null) return@PartyPage
        MainButton(stringResource(R.string.action_host), onHost, icon = R.drawable.ic_wifi)
        if (server.state.canStart) {
            OutlineButton(stringResource(R.string.action_start_here), onStart, Modifier.fillMaxWidth(), R.drawable.ic_play, Party.onHeader)
        } else {
            Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                OutlineButton(
                    stringResource(R.string.action_stop), onStop, Modifier.weight(1f), R.drawable.ic_stop,
                    Party.onHeader, server.state.isOn,
                )
                OutlineButton(
                    stringResource(R.string.action_restart), onRestart, Modifier.weight(1f), R.drawable.ic_restart,
                    Party.onHeader, server.state.isOn,
                )
            }
        }
    }) {
        state.error?.let { Notice(it.message(), error = true) }
        if (state.offline) AgentOffline()
        if (state.missing) Notice(stringResource(R.string.detail_missing))
        if (server == null) return@PartyPage
        server.lastError?.let { Notice(it, error = true) }
        if (server.isOutdated) OutdatedNotice(onRestart)
        ProtocolNotice(server)
        Issues(server.issues)
        if (server.services.any { it.missing }) {
            OutlineButton(stringResource(R.string.images_import), onImages, Modifier.fillMaxWidth(), R.drawable.ic_box)
        }
        Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            Tile(state.uptime?.let { durationText(it) } ?: "-", stringResource(R.string.detail_uptime), Modifier.weight(1f))
            Tile(server.restarts.toString(), stringResource(R.string.detail_restarts), Modifier.weight(1f))
        }
        if (server.memory > 0) {
            Text(
                stringResource(R.string.detail_usage, server.cpu, Formatter.formatShortFileSize(context, server.memory)),
                color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodySmall,
            )
        }
        PartyCard {
            Text(stringResource(R.string.detail_address), color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.labelMedium)
            SelectionContainer { Text(server.localLink, style = MaterialTheme.typography.bodyLarge) }
            if (server.state == ServerState.RUNNING && server.opensInBrowser) {
                OutlineButton(stringResource(R.string.action_open), { context.openLink(server.localLink) }, Modifier.fillMaxWidth(), R.drawable.ic_open)
            }
        }
        if (server.services.size > 1) ServicesCard(server.services)
        LogCard(state.log, state.service ?: server.main, server.services.map { it.name }, onLog)
        extra(server)
        if (server.state.canEdit) {
            OutlineButton(
                stringResource(if (server.isCompose) R.string.detail_files else R.string.detail_edit),
                { onEdit(server.isCompose) }, Modifier.fillMaxWidth(),
            )
            OutlineButton(
                stringResource(R.string.detail_remove), { asking = true }, Modifier.fillMaxWidth(),
                color = MaterialTheme.colorScheme.error,
            )
        } else {
            Text(
                stringResource(R.string.detail_edit_stopped),
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                style = MaterialTheme.typography.bodySmall,
            )
        }
    }
    if (asking && server != null) {
        AlertDialog(
            onDismissRequest = { asking = false },
            title = { Text(stringResource(R.string.remove_title, server.name)) },
            text = { Text(stringResource(if (server.isCompose) R.string.remove_text_compose else R.string.remove_text)) },
            confirmButton = {
                TextButton({ asking = false; onRemove() }) {
                    Text(stringResource(R.string.action_remove), color = MaterialTheme.colorScheme.error)
                }
            },
            dismissButton = { TextButton({ asking = false }) { Text(stringResource(R.string.action_cancel)) } },
        )
    }
}

@Composable
private fun OutdatedNotice(onRestart: () -> Unit) = PartyCard {
    Text(stringResource(R.string.outdated_text), style = MaterialTheme.typography.bodyLarge)
    OutlineButton(stringResource(R.string.outdated_restart), onRestart, Modifier.fillMaxWidth(), R.drawable.ic_restart)
}

@Composable
private fun Tile(value: String, label: String, modifier: Modifier) {
    Surface(modifier.semantics(mergeDescendants = true) {}, MaterialTheme.shapes.large, MaterialTheme.colorScheme.surfaceContainer) {
        Column(Modifier.padding(18.dp, 16.dp)) {
            Text(value, style = MaterialTheme.typography.headlineSmall)
            Text(label, color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.labelMedium)
        }
    }
}

@Composable
private fun ServicesCard(services: List<Service>) = PartyCard {
    SectionTitle(stringResource(R.string.detail_services))
    services.forEach { service ->
        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(service.name, style = MaterialTheme.typography.titleSmall)
            StateLine(service.state)
            service.lastError?.let { Text(it, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall) }
        }
    }
}

@Composable
private fun LogCard(log: String, shown: String, services: List<String>, onLog: (String) -> Unit) {
    val scroll = rememberScrollState()
    // Follows new lines unless the user scrolled up to read. Only scrolling changes that: when new lines arrive, the view
    // is no longer at the end although it was.
    var follow by rememberSaveable(shown) { mutableStateOf(true) }
    LaunchedEffect(scroll, shown) {
        snapshotFlow { scroll.isScrollInProgress }.drop(1).collect { moving -> if (!moving) follow = !scroll.canScrollForward }
    }
    LaunchedEffect(log, scroll.maxValue, shown) { if (follow) scroll.scrollTo(scroll.maxValue) }
    val label = stringResource(R.string.detail_log_label)
    PartyCard {
        SectionTitle(stringResource(R.string.detail_log))
        if (services.size > 1) {
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                services.forEach {
                    FilterChip(
                        it == shown, { onLog(it) }, { Text(it) }, Modifier.heightIn(min = 48.dp),
                        // Not only the colour says which one it is.
                        leadingIcon = if (it == shown) ({ Icon(painterResource(R.drawable.ic_check), null, Modifier.size(18.dp)) }) else null,
                    )
                }
            }
        }
        if (log.isBlank()) {
            Text(stringResource(R.string.detail_log_empty), style = MaterialTheme.typography.bodyMedium)
        } else {
            // Only when the log changed, not at every redraw.
            val tail = remember(log) { log.trimEnd().lines().takeLast(300).joinToString("\n") }
            SelectionContainer(Modifier.semantics { contentDescription = label }) {
                Text(
                    tail,
                    Modifier.fillMaxWidth().heightIn(max = 320.dp).verticalScroll(scroll).horizontalScroll(rememberScrollState()),
                    style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                    softWrap = false,
                )
            }
            // All that the agent sent, with secrets already hidden, not only the lines above.
            val context = LocalContext.current
            OutlineButton(stringResource(R.string.detail_log_copy), { context.copy(log) }, Modifier.fillMaxWidth())
        }
    }
}

@Composable
private fun durationText(d: Duration): String = when {
    d.toHours() > 0 -> stringResource(R.string.duration_hours, d.toHours().toInt(), (d.toMinutes() % 60).toInt())
    d.toMinutes() > 0 -> stringResource(R.string.duration_minutes, d.toMinutes().toInt())
    else -> stringResource(R.string.duration_seconds, d.seconds.toInt())
}
