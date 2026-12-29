package app.mobile.ui.host

import android.Manifest
import android.content.Context
import android.content.Intent
import android.os.Build
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.core.content.FileProvider
import androidx.hilt.lifecycle.viewmodel.compose.hiltViewModel
import androidx.lifecycle.SavedStateHandle
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import app.mobile.R
import app.mobile.agent.AgentClient
import app.mobile.agent.Failure
import app.mobile.agent.failure
import app.mobile.agent.isNoAnswer
import app.mobile.core.HostMode
import app.mobile.core.HostProblem
import app.mobile.core.HotspotBand
import app.mobile.core.HotspotWish
import app.mobile.core.PhoneHealth
import app.mobile.core.Server
import app.mobile.core.ServerState
import app.mobile.core.WifiNetwork
import app.mobile.core.linkAt
import app.mobile.data.AppSettings
import app.mobile.hosting.HostController
import app.mobile.hosting.HostState
import app.mobile.hosting.Hotspot
import app.mobile.hosting.PhoneMonitor
import app.mobile.ui.common.AgentOffline
import app.mobile.ui.common.MainButton
import app.mobile.ui.common.Notice
import app.mobile.ui.common.OutlineButton
import app.mobile.ui.common.PartyCard
import app.mobile.ui.common.PartyPage
import app.mobile.ui.common.PhoneStatus
import app.mobile.ui.common.ProtocolNotice
import app.mobile.ui.common.Pills
import app.mobile.ui.common.QrImage
import app.mobile.ui.common.SectionTitle
import app.mobile.ui.common.StateLine
import app.mobile.ui.common.message
import app.mobile.ui.common.open
import app.mobile.ui.theme.Party
import dagger.hilt.android.lifecycle.HiltViewModel
import java.io.File
import java.io.IOException
import javax.inject.Inject
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** What the user chooses before hosting. Null until the saved values are known. */
data class HostChoice(val mode: HostMode, val system: WifiNetwork, val app: HotspotWish)

data class HostScreenState(
    val server: Server? = null,
    val choice: HostChoice? = null,
    val host: HostState = HostState(),
    val phone: PhoneHealth? = null,
    val error: Failure? = null,
    /** The agent did not answer when this screen asked. */
    val offline: Boolean = false,
)

@HiltViewModel
class HostViewModel @Inject constructor(
    saved: SavedStateHandle,
    private val client: AgentClient,
    private val settings: AppSettings,
    private val controller: HostController,
    monitor: PhoneMonitor,
) : ViewModel() {
    val id: String = checkNotNull(saved["id"])
    private val own = MutableStateFlow(HostScreenState())
    val state = combine(own, controller.state, monitor.health) { mine, host, phone -> mine.copy(phone = phone, host = host, server = host.server?.takeIf { it.id == id } ?: mine.server) }
        .stateIn(viewModelScope, SharingStarted.WhileSubscribed(5_000), HostScreenState())
    private val _authority = MutableStateFlow<String?>(null)

    /** The certificate to share, once it was asked for. */
    val authority = _authority.asStateFlow()

    init {
        viewModelScope.launch {
            val choice = HostChoice(settings.hostMode.first(), settings.systemHotspot.first(), settings.appHotspot.first())
            own.update { it.copy(choice = choice) }
        }
        load()
    }

    fun load() = act { val server = client.server(id); own.update { it.copy(server = server) } }

    fun choose(choice: HostChoice) = own.update { it.copy(choice = choice) }

    fun start() {
        val choice = own.value.choice ?: return
        viewModelScope.launch {
            settings.setHostMode(choice.mode)
            settings.setSystemHotspot(choice.system.copy(name = choice.system.name.trim()))
            settings.setAppHotspot(choice.app)
            controller.start(id, choice.mode)
        }
    }

    fun stop() = controller.stop()
    fun startServer() = controller.startServer()
    fun useAddress(address: String) = controller.choose(address)
    fun askAuthority() = act { _authority.value = client.authority() }
    fun authorityShared() { _authority.value = null }

    private fun act(call: suspend () -> Unit) {
        viewModelScope.launch {
            var offline = false
            val error = try { call(); null } catch (e: IOException) { offline = e.isNoAnswer; e.failure() }
            own.update { it.copy(error = error.takeUnless { offline }, offline = offline) }
        }
    }
}

@Composable
fun HostScreen(onBack: () -> Unit, model: HostViewModel = hiltViewModel()) {
    val state by model.state.collectAsStateWithLifecycle()
    val authority by model.authority.collectAsStateWithLifecycle()
    val context = LocalContext.current
    var denied by rememberSaveable { mutableStateOf(false) }
    // Hosting works without the notification permission. Only the hotspot of the app needs its own.
    val ask = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) { granted ->
        denied = granted[Hotspot.permission] == false
        if (!denied) model.start()
    }
    LaunchedEffect(authority) {
        authority?.let { context.shareAuthority(it); model.authorityShared() }
    }
    HostContent(
        state, model.id, denied, onBack, model::choose,
        onStart = {
            val needed = buildList {
                if (Build.VERSION.SDK_INT >= 33) add(Manifest.permission.POST_NOTIFICATIONS)
                if (state.choice?.mode == HostMode.APP) {
                    add(Hotspot.permission)
                    if (Build.VERSION.SDK_INT < 33) add(Manifest.permission.ACCESS_COARSE_LOCATION)
                }
            }
            if (needed.isEmpty()) model.start() else ask.launch(needed.toTypedArray())
        },
        model::stop, model::useAddress, model::askAuthority, model::startServer, model::load,
    )
}

private suspend fun Context.shareAuthority(pem: String) {
    val uri = withContext(Dispatchers.IO) {
        val file = File(File(cacheDir, "shared").apply { mkdirs() }, "phone-servers.crt")
        file.writeText(pem)
        FileProvider.getUriForFile(this@shareAuthority, "$packageName.files", file)
    }
    val send = Intent(Intent.ACTION_SEND).setType("application/x-x509-ca-cert").putExtra(Intent.EXTRA_STREAM, uri)
        .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
    open(Intent.createChooser(send, null))
}

/** Android has no official way to open the page of the hotspot itself, but most phones know this one. */
private fun Context.openHotspotSettings() {
    val direct = Intent().setClassName("com.android.settings", "com.android.settings.TetherSettings").addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
    if (runCatching { startActivity(direct) }.isFailure) open(Intent(Settings.ACTION_WIRELESS_SETTINGS))
}

@Composable
fun HostContent(
    state: HostScreenState,
    id: String,
    denied: Boolean,
    onBack: () -> Unit,
    onChoice: (HostChoice) -> Unit,
    onStart: () -> Unit,
    onStop: () -> Unit,
    onAddress: (String) -> Unit,
    onAuthority: () -> Unit,
    onStartServer: () -> Unit,
    onReload: () -> Unit,
) {
    val hosting = state.host.serverId == id
    val ready = hosting && state.host.address != null && state.server?.state == ServerState.RUNNING
    // How it ended, if it will not get ready by itself.
    val ended = state.server?.state?.takeIf { hosting && state.host.tried && (it.canStart || it == ServerState.UNHEALTHY) }
    val title = when {
        ready -> stringResource(R.string.host_title_ready)
        ended?.canStart == true && state.host.refused != null -> stringResource(R.string.host_title_failed)
        ended == ServerState.FAILED -> stringResource(R.string.host_title_failed)
        ended == ServerState.STOPPED -> stringResource(R.string.host_title_stopped)
        ended == ServerState.UNHEALTHY -> stringResource(R.string.host_title_unhealthy)
        hosting -> stringResource(R.string.host_title_starting)
        else -> stringResource(R.string.host_title, state.server?.name.orEmpty())
    }
    val choice = state.choice
    PartyPage(title, state.server?.name?.takeIf { hosting }, onBack, headerContent = {
        if (hosting) {
            if (!ready && ended == null && state.host.problem == null) LinearProgressIndicator(Modifier.fillMaxWidth(), Party.onHeader, Party.headerTrack)
            if (ended?.canStart == true && state.host.problem == null) {
                OutlineButton(stringResource(R.string.host_start_server), onStartServer, Modifier.fillMaxWidth(), R.drawable.ic_play, Party.onHeader)
            }
            OutlineButton(stringResource(R.string.host_stop), onStop, Modifier.fillMaxWidth(), R.drawable.ic_stop, Party.onHeader)
        }
    }) {
        state.error?.let { Notice(it.message(), error = true) }
        // While hosting, its own problem says so.
        if (state.offline && !hosting) AgentOffline(onReload)
        PhoneStatus(state.phone)
        when {
            hosting -> Hosting(state.host, state.server, onAddress, onAuthority)
            state.host.serverId != null -> {
                Notice(stringResource(R.string.host_other, state.host.server?.name ?: state.host.serverId))
                OutlineButton(stringResource(R.string.host_stop), onStop, Modifier.fillMaxWidth(), R.drawable.ic_stop)
            }
            choice != null -> Choice(choice, denied, onChoice, onStart)
        }
    }
}

@Composable
private fun ColumnScope.Choice(choice: HostChoice, denied: Boolean, onChoice: (HostChoice) -> Unit, onStart: () -> Unit) {
    val context = LocalContext.current
    SectionTitle(stringResource(R.string.host_how))
    Pills(
        listOf(
            HostMode.SYSTEM to stringResource(R.string.host_mode_system),
            HostMode.APP to stringResource(R.string.host_mode_app),
            HostMode.WIFI to stringResource(R.string.host_mode_wifi),
        ),
        choice.mode,
    ) { onChoice(choice.copy(mode = it)) }
    val text = when (choice.mode) {
        HostMode.SYSTEM -> R.string.host_system_text
        HostMode.APP -> R.string.host_app_text
        HostMode.WIFI -> R.string.host_wifi_text
    }
    Text(stringResource(text), style = MaterialTheme.typography.bodyLarge)
    val valid = when (choice.mode) {
        HostMode.SYSTEM -> {
            val wifi = choice.system
            OutlineButton(stringResource(R.string.host_system_open), { context.openHotspotSettings() }, Modifier.fillMaxWidth(), R.drawable.ic_wifi)
            NetworkFields(wifi.name, wifi.password, optional = false) { n, p -> onChoice(choice.copy(system = wifi.copy(name = n, password = p))) }
            Row(
                Modifier.fillMaxWidth().heightIn(min = 48.dp).toggleable(wifi.hidden, role = Role.Switch) { onChoice(choice.copy(system = wifi.copy(hidden = it))) },
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(stringResource(R.string.host_hidden), Modifier.weight(1f), style = MaterialTheme.typography.bodyLarge)
                Switch(wifi.hidden, onCheckedChange = null)
            }
            wifi.isComplete
        }
        HostMode.APP -> {
            if (Hotspot.canChooseBand) {
                Text(stringResource(R.string.host_band), style = MaterialTheme.typography.labelLarge)
                Pills(
                    listOf(
                        HotspotBand.AUTO to stringResource(R.string.host_band_auto),
                        HotspotBand.GHZ_2 to stringResource(R.string.host_band_2),
                        HotspotBand.GHZ_5 to stringResource(R.string.host_band_5),
                    ),
                    choice.app.band,
                ) { onChoice(choice.copy(app = choice.app.copy(band = it))) }
            }
            if (Hotspot.canChooseNetwork) {
                NetworkFields(choice.app.name, choice.app.password, optional = true) { n, p -> onChoice(choice.copy(app = choice.app.copy(name = n, password = p))) }
            }
            if (denied) Notice(stringResource(R.string.host_denied), error = true)
            !Hotspot.canChooseNetwork || choice.app.isValid
        }
        HostMode.WIFI -> true
    }
    if (valid) MainButton(stringResource(R.string.host_start), onStart, icon = R.drawable.ic_play) else Notice(stringResource(R.string.host_incomplete))
}

@Composable
private fun NetworkFields(name: String, password: String, optional: Boolean, onChange: (String, String) -> Unit) {
    val keyboard = KeyboardOptions(autoCorrectEnabled = false, keyboardType = KeyboardType.Ascii)
    OutlinedTextField(
        name, { onChange(it, password) }, Modifier.fillMaxWidth(),
        label = { Text(stringResource(R.string.host_wifi_name)) },
        supportingText = if (optional) ({ Text(stringResource(R.string.host_wifi_optional)) }) else null,
        singleLine = true, keyboardOptions = keyboard,
    )
    // Not hidden: the next screen shows it to everybody in the room.
    OutlinedTextField(
        password, { onChange(name, it) }, Modifier.fillMaxWidth(),
        label = { Text(stringResource(R.string.host_wifi_password)) },
        supportingText = { Text(stringResource(R.string.host_wifi_password_help)) },
        isError = password.isNotEmpty() && password.length !in 8..63,
        singleLine = true, keyboardOptions = keyboard,
    )
}

@Composable
private fun ColumnScope.Hosting(host: HostState, server: Server?, onAddress: (String) -> Unit, onAuthority: () -> Unit) {
    when (host.problem) {
        HostProblem.HOTSPOT_REFUSED -> {
            Notice(stringResource(R.string.host_refused), error = true)
            host.detail?.let { Text(stringResource(R.string.setup_details, it), style = MaterialTheme.typography.bodySmall) }
            return
        }
        HostProblem.HOTSPOT_STOPPED -> { Notice(stringResource(R.string.host_stopped), error = true); return }
        HostProblem.AGENT -> AgentOffline()
        null -> Unit
    }
    host.refused?.let { Notice(stringResource(R.string.host_agent_refused, it), error = true) }
    if (host.moved) Notice(stringResource(R.string.host_moved), error = true)
    val address = host.address
    if (address == null) {
        val text = when (host.mode) {
            HostMode.SYSTEM -> R.string.host_waiting_system
            HostMode.APP -> R.string.host_waiting_app
            HostMode.WIFI -> R.string.host_waiting_wifi
        }
        Notice(stringResource(text))
    }
    host.wifi?.let { wifi ->
        PartyCard {
            SectionTitle(stringResource(R.string.host_step_wifi))
            QrImage(wifi.toQrText(), stringResource(R.string.host_qr_wifi, wifi.name), Modifier.align(Alignment.CenterHorizontally))
            SelectionContainer {
                Text(
                    if (wifi.password.isEmpty()) stringResource(R.string.host_wifi_open, wifi.name)
                    else stringResource(R.string.host_wifi_details, wifi.name, wifi.password),
                    style = MaterialTheme.typography.bodyLarge,
                )
            }
            if (wifi.hidden) Notice(stringResource(R.string.host_wifi_hidden))
            Text(stringResource(R.string.host_no_internet), style = MaterialTheme.typography.bodySmall)
        }
    }
    if (address == null || server == null) return
    PartyCard {
        SectionTitle(stringResource(if (host.wifi == null) R.string.host_open else R.string.host_step_open))
        StateLine(server.state)
        server.lastError?.let { Notice(it, error = true) }
        val link = server.linkAt(address)
        if (server.state == ServerState.RUNNING) {
            QrImage(link, stringResource(R.string.host_qr_open, link), Modifier.align(Alignment.CenterHorizontally))
        }
        SelectionContainer { Text(link, style = MaterialTheme.typography.titleMedium) }
        ProtocolNotice(server)
        if (link.startsWith("https://")) {
            Text(stringResource(R.string.host_certificate), style = MaterialTheme.typography.bodySmall)
            if (server.tls) OutlineButton(stringResource(R.string.host_certificate_share), onAuthority, Modifier.fillMaxWidth())
        }
    }
    if (host.exposed.isNotEmpty()) Notice(stringResource(R.string.host_exposed, host.exposed.joinToString()), error = true)
    if (host.others.isNotEmpty()) {
        Text(stringResource(R.string.host_other_address), style = MaterialTheme.typography.bodySmall)
        host.others.forEach { OutlineButton(it, { onAddress(it) }, Modifier.fillMaxWidth()) }
    }
}
