package app.mobile.hosting

import android.content.Context
import android.content.Intent
import androidx.core.content.ContextCompat
import app.mobile.agent.AgentClient
import app.mobile.agent.AgentRefused
import app.mobile.agent.HostApi
import app.mobile.core.HostMode
import app.mobile.core.HostProblem
import app.mobile.core.HotspotWish
import app.mobile.core.Server
import app.mobile.core.WifiNetwork
import app.mobile.data.AppSettings
import dagger.hilt.android.qualifiers.ApplicationContext
import java.io.IOException
import javax.inject.Inject
import javax.inject.Singleton
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

data class HostState(
    /** Null while nobody hosts. */
    val serverId: String? = null,
    val mode: HostMode = HostMode.SYSTEM,
    val server: Server? = null,
    /** Null if the devices are in the same network already, or if it is not known yet. */
    val wifi: WifiNetwork? = null,
    /** Null until the phone has an address in the network of the devices. */
    val address: String? = null,
    val others: List<String> = emptyList(),
    /** The address is not the one that devices saw first. */
    val moved: Boolean = false,
    /** Ports that should be private but are not. */
    val exposed: List<Int> = emptyList(),
    val problem: HostProblem? = null,
    val detail: String? = null,
    /** Why the agent would not do what hosting asked for, in its own words. */
    val refused: String? = null,
    /** Hosting has seen to the start of the server, so one that does not run now stays like that. */
    val tried: Boolean = false,
)

/** The foreground service that keeps the app alive while it hosts. */
interface HostKeeper {
    fun start()
    fun stop()
}

class ServiceKeeper @Inject constructor(@ApplicationContext private val context: Context) : HostKeeper {
    override fun start() = ContextCompat.startForegroundService(context, Intent(context, HostService::class.java))
    override fun stop() { context.stopService(Intent(context, HostService::class.java)) }
}

/** Keeps a server reachable for devices: hotspot, address and certificate. [HostService] keeps this process alive. */
@Singleton
class HostController internal constructor(
    private val keeper: HostKeeper,
    private val client: HostApi,
    private val appHotspot: Flow<HotspotWish>,
    private val systemHotspot: Flow<WifiNetwork>,
    private val hotspot: HostNetwork,
    private val scope: CoroutineScope,
    private val io: CoroutineDispatcher,
) {
    @Inject constructor(keeper: ServiceKeeper, client: AgentClient, settings: AppSettings, hotspot: Hotspot) : this(
        keeper, client, settings.appHotspot, settings.systemHotspot, hotspot,
        CoroutineScope(SupervisorJob() + Dispatchers.Main), Dispatchers.IO,
    )

    private var job: Job? = null
    private var started = false // this controller turned the server on, or may have
    private var cleanup: Job? = null
    private var chosen: String? = null
    private var toStart = false // once; later the user may stop the server without ending the hotspot
    private val _state = MutableStateFlow(HostState())
    val state = _state.asStateFlow()

    fun start(id: String, mode: HostMode) {
        if (_state.value.serverId != null) return
        started = false
        chosen = null
        _state.value = HostState(id, mode)
        keeper.start()
        job = scope.launch {
            cleanup?.join() // or it could stop what this one starts
            host(id, mode)
        }
    }

    /** Ends the hotspot of the app, and the server too if hosting started it. */
    fun stop() {
        val id = _state.value.serverId ?: return
        val hosting = job
        hosting?.cancel()
        val mine = started
        hotspot.stop()
        _state.value = HostState()
        keeper.stop()
        cleanup = scope.launch {
            hosting?.join() // a start that is still on its way must not come after the stop
            // One must not keep the other from being sent.
            if (mine) try { client.stop(id) } catch (_: IOException) { } // the agent does not run, so neither does the server
            try { client.setHostAddress("") } catch (_: IOException) { }
        }
    }

    /** Starts the server again, after it failed or was stopped. */
    fun startServer() {
        toStart = true
        _state.update { it.copy(tried = false, refused = null) }
    }

    /** The user knows better which network the devices are in. */
    fun choose(address: String) { chosen = address }

    private suspend fun host(id: String, mode: HostMode) {
        when (mode) {
            HostMode.APP -> {
                val wifi = try {
                    hotspot.start(appHotspot.first()) {
                        _state.update { it.copy(problem = HostProblem.HOTSPOT_STOPPED, wifi = null, address = null) }
                    }
                } catch (e: HotspotRefused) {
                    _state.update { it.copy(problem = HostProblem.HOTSPOT_REFUSED, detail = e.cause?.message ?: e.message) }
                    return
                }
                // It may have stopped again already, and then there is no network to show.
                _state.update { if (it.problem == null) it.copy(wifi = wifi) else it }
            }
            HostMode.SYSTEM -> {
                val wifi = systemHotspot.first()
                _state.update { it.copy(wifi = wifi.takeIf { w -> w.isComplete }) }
            }
            HostMode.WIFI -> Unit
        }
        var reported: String? = null
        var first: String? = null
        // A refusal is not repeated by itself: the reason would be the same, and the user has to change something.
        var startRefused: String? = null
        var addressRefused: String? = null
        toStart = true
        while (true) {
            if (_state.value.problem != HostProblem.HOTSPOT_STOPPED) {
                val all = withContext(io) { hotspot.addresses(mode) }.map { it.address }
                val address = chosen?.takeIf { it in all } ?: all.firstOrNull()
                if (first == null) first = address
                try {
                    // Before the start, so that the certificate is there when the server reads it.
                    if (address != null && address != reported) {
                        addressRefused = try { client.setHostAddress(address); null } catch (e: AgentRefused) { e.message }
                        reported = address
                    }
                    var server = client.server(id)
                    if (!server.state.canStart) startRefused = null // somebody else started it
                    if (address != null && toStart) {
                        startRefused = null
                        if (server.state.canStart) {
                            val before = started
                            // Before it is sent: if hosting stops now, or the answer gets lost, the server may run.
                            started = true
                            server = try {
                                client.start(id)
                            } catch (e: AgentRefused) {
                                started = before
                                if (e.code == 404) throw e // the server was removed
                                startRefused = e.message
                                server
                            }
                        }
                        toStart = false
                    }
                    val exposed = if (address == null) emptyList() else client.exposed(id)
                    // The hotspot may have stopped during the calls. That stays: it does not come back.
                    val refused = startRefused ?: addressRefused
                    _state.update {
                        if (it.problem == HostProblem.HOTSPOT_STOPPED) it.copy(server = server)
                        else it.copy(server = server, tried = !toStart, address = address, others = all - setOfNotNull(address),
                            moved = address != null && address != first, exposed = exposed, problem = null, detail = null, refused = refused)
                    }
                } catch (e: IOException) {
                    if (e is AgentRefused && e.code == 404) { stop(); return } // the server was removed
                    reported = null // a new agent has forgotten it
                    _state.update {
                        if (it.problem == HostProblem.HOTSPOT_STOPPED) it
                        else it.copy(address = address, problem = HostProblem.AGENT, detail = e.message)
                    }
                }
            }
            delay(2_000)
        }
    }
}
