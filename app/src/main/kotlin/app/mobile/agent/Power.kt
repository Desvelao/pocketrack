package app.mobile.agent

import android.content.Context
import app.mobile.R
import app.mobile.core.AgentScripts
import app.mobile.core.ServerState
import app.mobile.core.TestServer
import app.mobile.data.AppSettings
import app.mobile.data.PowerSettings
import app.mobile.data.wakeLockWanted
import app.mobile.hosting.HostController
import app.mobile.termux.Termux
import app.mobile.termux.TermuxApi
import dagger.hilt.android.qualifiers.ApplicationContext
import java.io.IOException
import javax.inject.Inject
import javax.inject.Singleton
import kotlin.time.Duration.Companion.seconds
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first

/** Turns everything off to save the battery and on again as it was, and stops or starts the agent alone. */
@Singleton
class Power internal constructor(
    private val termux: TermuxApi,
    private val installer: Installer,
    private val client: SetupApi,
    private val settings: PowerSettings,
    private val folder: () -> String,
    private val unpublish: () -> Unit,
) {
    @Inject constructor(
        @ApplicationContext context: Context, termux: Termux, installer: AgentInstaller, client: AgentClient,
        settings: AppSettings, hosting: HostController,
    ) : this(termux, installer, client, settings, { AgentScripts.folder(context.getString(R.string.app_name)) }, hosting::stop)

    /**
     * Stops publishing, the servers, the agent and the wake lock, and remembers the servers that were on. Null if it did;
     * else the app stays on.
     */
    suspend fun turnOff(): Failure? {
        val failure = try {
            unpublish()
            settings.setAgentStopped(false)
            // Servers outlive their agent, so one is needed to stop them.
            if (installer.statusOrNull() == null) installer.wake()
            stopEverything()
        } catch (e: IOException) {
            e.failure()
        }
        if (failure != null) settings.setOff(false)
        return failure
    }

    private suspend fun stopEverything(): Failure? {
        val servers = client.servers()
        val on = servers.filter { it.id != TestServer.ID && (it.state.isOn || it.state == ServerState.WAITING) }
        // With what an attempt that failed had seen: some of those may be stopped by now.
        settings.setResume(settings.resume.first() + on.map { it.id })
        // Before anything ends, so that no screen wakes the agent again.
        settings.setOff(true)
        servers.filterNot { it.state.canStart }.forEach { client.stop(it.id) }
        var tries = 0
        while (client.servers().any { !it.state.canStart && it.state != ServerState.DONE }) {
            if (++tries > 120) return Failure(R.string.error_still_running)
            delay(500)
        }
        return run(AgentScripts.stop(folder()))
    }

    /** Starts the agent and the servers that [turnOff] stopped. Null if all of it worked. */
    suspend fun turnOn(): Failure? {
        settings.setOff(false)
        settings.setAgentStopped(false)
        try {
            installer.wake()
        } catch (e: IOException) {
            settings.setOff(true)
            return e.failure()
        }
        val refused = mutableListOf<String>()
        try {
            for (id in settings.resume.first()) {
                try {
                    client.start(id)
                } catch (e: AgentRefused) {
                    if (e.code != 404) refused += "$id: ${e.message}" // else it was removed since
                }
            }
        } catch (e: IOException) {
            return e.failure() // the list stays for the next time
        }
        settings.setResume(emptySet())
        // An agent that ran already did not take the lock again.
        val lock = if (settings.wakeLockWanted()) run(AgentScripts.WAKE_LOCK) else null
        return if (refused.isEmpty()) lock else Failure(reason = refused.joinToString("\n"))
    }

    /** Stops the agent and leaves the servers running. Null if it did. */
    suspend fun stopAgent(): Failure? {
        // Before it ends, so that no screen wakes it again.
        settings.setAgentStopped(true)
        val failure = try {
            val running = client.servers().any { !it.state.canStart && it.state != ServerState.DONE }
            run(AgentScripts.stopAgent(folder(), running))
        } catch (e: IOException) {
            e.failure()
        }
        if (failure != null) settings.setAgentStopped(false)
        return failure
    }

    /** Starts the agent, whether the user stopped it or it does not answer. Null if it did. */
    suspend fun startAgent(): Failure? {
        val stopped = settings.agentStopped.first()
        settings.setAgentStopped(false)
        return try {
            installer.wake()
            null
        } catch (e: IOException) {
            settings.setAgentStopped(stopped)
            e.failure()
        }
    }

    private suspend fun run(script: String): Failure? {
        val result = termux.run(script, 30.seconds) ?: return Failure(R.string.error_termux_silent)
        if (result.ok) return null
        return Failure(R.string.error_termux_failed, result.error.ifBlank { result.output }.trim().ifBlank { "code ${result.exitCode}" })
    }
}
