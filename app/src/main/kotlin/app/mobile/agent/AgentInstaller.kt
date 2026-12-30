package app.mobile.agent

import android.content.Context
import android.os.Build
import app.mobile.BuildConfig
import app.mobile.R
import app.mobile.core.AgentScripts
import app.mobile.core.AgentStatus
import app.mobile.data.AppSettings
import app.mobile.data.wakeLockWanted
import app.mobile.termux.Termux
import app.mobile.termux.TermuxResult
import dagger.hilt.android.qualifiers.ApplicationContext
import java.io.FileNotFoundException
import java.io.IOException
import java.security.MessageDigest
import javax.inject.Inject
import javax.inject.Singleton
import kotlin.time.Duration.Companion.seconds
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull

/** What the setup needs of [AgentInstaller]. */
interface Installer {
    /** False if this app has no agent for the processor of this phone. */
    val isSupported: Boolean get() = true
    suspend fun install(): AgentStatus
    suspend fun statusOrNull(): AgentStatus?
    /** Starts the agent if it does not run, and installs it if it is missing or old. */
    suspend fun wake(): AgentStatus
}

/** Puts the agent into Termux and keeps it running. */
@Singleton
class AgentInstaller @Inject constructor(
    @ApplicationContext private val context: Context,
    private val termux: Termux,
    private val client: AgentClient,
    private val settings: AppSettings,
) : Installer {
    class Unsupported : AppFailure(R.string.setup_agent_unsupported)

    private val lock = Mutex()

    private val folder get() = AgentScripts.folder(context.getString(R.string.app_name))

    /** What is remembered of an installation: with another binary or another name, it is made again. */
    private fun installed(sha256: String) = "$sha256:$folder"

    private val asset get() = "agent-${Build.SUPPORTED_ABIS.first()}"

    override val isSupported: Boolean get() = runCatching { asset in context.assets.list("").orEmpty() }.getOrDefault(true)

    /** Installs the agent of this app and starts it. Throws [IOException] with the reason if that fails. */
    override suspend fun install(): AgentStatus = lock.withLock {
        put()
        val status = launch() ?: throw AppFailure(R.string.error_agent_vanished)
        settings.setAgentStopped(false)
        status
    }

    override suspend fun wake(): AgentStatus {
        if (settings.off.first()) throw AppFailure(R.string.error_off)
        if (settings.agentStopped.first()) throw AppFailure(R.string.error_agent_stopped)
        val current = runCatching {
            settings.installedAgent.first() == installed(binary().second) && settings.agentCertificate() != null
        }.getOrDefault(true)
        if (!current) return install()
        // Termux may have lost its files since, which only the script that starts the agent can tell.
        return lock.withLock {
            try {
                client.status()
            } catch (_: AgentUntrusted) {
                null // Termux may have a new certificate: installing asks for it again
            } catch (_: IOException) {
                launch()
            }
        } ?: install()
    }

    private suspend fun put() {
        val (binary, sha256) = binary()
        val token = settings.tokenOrNew()
        val result = OneFileServer(binary).use { server ->
            // Stopping the servers of an earlier folder can take a while.
            termux.run(AgentScripts.install(folder, BuildConfig.APPLICATION_ID, server.port, server.path, sha256, token), 150.seconds)
        } ?: throw AppFailure(R.string.error_termux_silent)
        if (!result.ok) throw AppFailure(R.string.error_termux_failed, result.reason())
        val certificate = CERTIFICATE.find(result.output)?.value
            ?: throw AppFailure(R.string.error_termux_failed, result.reason())
        settings.setAgentCertificate(certificate)
        settings.setInstalledAgent(installed(sha256))
    }

    override suspend fun statusOrNull(): AgentStatus? = try { client.status() } catch (_: IOException) { null }

    /** Null if Termux has no agent. */
    private suspend fun launch(): AgentStatus? {
        val command = termux.start(AgentScripts.run(folder, settings.wakeLockWanted())) ?: throw AppFailure(R.string.error_termux_refused)
        command.use {
            repeat(40) {
                statusOrNull()?.let { return it }
                // The script only ends if the agent does.
                val ended = withTimeoutOrNull(500) { command.result.await() } ?: return@repeat
                if (ended.exitCode == AgentScripts.MISSING_EXIT) return null
                return statusOrNull() ?: throw AppFailure(R.string.error_agent_ended, ended.reason())
            }
        }
        throw AppFailure(R.string.error_agent)
    }

    private companion object {
        val CERTIFICATE = Regex("-----BEGIN CERTIFICATE-----[A-Za-z0-9+/=\\s]+-----END CERTIFICATE-----")
    }

    private fun TermuxResult.reason() = error.ifBlank { output }.trim().ifBlank { "code $exitCode" }

    private suspend fun binary(): Pair<ByteArray, String> = withContext(Dispatchers.IO) {
        val bytes = try {
            context.assets.open(asset).use { it.readBytes() }
        } catch (_: FileNotFoundException) {
            throw Unsupported()
        }
        bytes to MessageDigest.getInstance("SHA-256").digest(bytes).joinToString("") { "%02x".format(it) }
    }
}
