package app.mobile.agent

import android.net.Uri
import app.mobile.R
import app.mobile.core.AgentJson
import app.mobile.core.AgentStatus
import app.mobile.core.BackupGaps
import app.mobile.core.BackupRequest
import app.mobile.core.BundleContents
import app.mobile.core.CleanupRequest
import app.mobile.core.ComposeDraft
import app.mobile.core.DownloadRequest
import app.mobile.core.GitJob
import app.mobile.core.GitRequest
import app.mobile.core.HostAddressReport
import app.mobile.core.ImageChoice
import app.mobile.core.ImageChoices
import app.mobile.core.ImagesView
import app.mobile.core.Problem
import app.mobile.core.PushCode
import app.mobile.core.RestoreDecision
import app.mobile.core.RestoreOffer
import app.mobile.core.Server
import app.mobile.core.ServerForm
import app.mobile.core.StorageView
import app.mobile.data.AppSettings
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.net.HttpURLConnection
import java.net.URL
import java.security.KeyStore
import java.security.cert.CertificateFactory
import java.util.Base64
import javax.inject.Inject
import javax.inject.Singleton
import javax.net.ssl.HttpsURLConnection
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLException
import javax.net.ssl.SSLHandshakeException
import javax.net.ssl.SSLSocketFactory
import javax.net.ssl.TrustManagerFactory
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.job
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** The agent understood the request and refused it. */
class AgentRefused(val code: Int, val problem: Problem) : IOException(problem.error)

/** Something answers on the port of the agent that cannot prove to be it. It got nothing: no token and no password. */
class AgentUntrusted : AppFailure(R.string.error_answer)

/**
 * Talks to the agent on this phone, over TLS with the one certificate that Termux reported. Every function throws
 * [IOException] if it does not answer.
 */
@Singleton
class AgentClient internal constructor(
    private val token: suspend () -> String?, private val certificate: suspend () -> String?, private val port: Int,
) :
    ImportApi, ExportApi, HostApi, FilesApi, EditApi, StorageApi, SaveApi, ImagesApi, SetupApi {
    @Inject constructor(settings: AppSettings) : this(settings::token, settings::agentCertificate, ServerForm.AGENT_PORT)

    override suspend fun status(): AgentStatus = json("GET", "status")
    override suspend fun servers(): List<Server> = json("GET", "projects")
    override suspend fun server(id: String): Server = json("GET", "projects/$id")
    override suspend fun create(manifest: String): Server = json("POST", "projects", manifest)
    override suspend fun update(id: String, manifest: String): Server =
        json("PUT", "projects/$id", manifest)
    override suspend fun delete(id: String) { call("DELETE", "projects/$id") }
    override suspend fun start(id: String): Server = json("POST", "projects/$id/start", "")
    override suspend fun stop(id: String): Server = json("POST", "projects/$id/stop", "")
    /** The agent does all of it, so it goes on if this app is closed. */
    override suspend fun restart(id: String): Server = json("POST", "projects/$id/restart", "")
    override suspend fun logs(id: String, service: String?): String =
        call("GET", "projects/$id/logs" + service?.let { "?service=" + Uri.encode(it) }.orEmpty())

    /** Says what would happen with a Compose project, without saving it. */
    override suspend fun check(draft: ComposeDraft): Server =
        json("POST", "compose/check", AgentJson.encodeToString(draft))
    override suspend fun create(draft: ComposeDraft): Server =
        json("POST", "compose", AgentJson.encodeToString(draft))
    override suspend fun files(id: String): List<String> = json("GET", "projects/$id/files")
    override suspend fun file(id: String, path: String): String = call("GET", "projects/$id/files/" + Uri.encode(path, "/"))
    override suspend fun saveFile(id: String, path: String, text: String) {
        call("PUT", "projects/$id/files/" + Uri.encode(path, "/"), text)
    }
    override suspend fun deleteFile(id: String, path: String) { call("DELETE", "projects/$id/files/" + Uri.encode(path, "/")) }

    override suspend fun images(): ImagesView = json("GET", "images")
    override suspend fun installDocker(): ImagesView = json("POST", "images/setup", "")
    override suspend fun deleteImage(id: String) { call("DELETE", "images/$id") }
    override suspend fun cancelUpload(id: String) { call("DELETE", "images/uploads/$id") }
    override suspend fun confirmUpload(id: String, choices: List<ImageChoice>) {
        call("POST", "images/uploads/$id/confirm", AgentJson.encodeToString(ImageChoices(choices)))
    }

    /** Gives an older build its names back. */
    override suspend fun rollBack(id: String) { call("POST", "images/$id/restore", "") }
    override suspend fun download(request: DownloadRequest) { call("POST", "images/download", AgentJson.encodeToString(request)) }
    override suspend fun cancelDownload() { call("DELETE", "images/download") }
    /** Forgets how the last job ended. */
    override suspend fun dismissJob() { call("DELETE", "images/job") }
    override suspend fun forgetRegistry(host: String) { call("DELETE", "registries/" + Uri.encode(host)) }
    override suspend fun pushCode(): PushCode = json("POST", "push-code", "")
    override suspend fun endPushCode() { call("DELETE", "push-code") }

    override suspend fun cancelGit() { call("DELETE", "git") }
    override suspend fun git(): GitJob = json("GET", "git")
    override suspend fun clone(request: GitRequest): GitJob = json("POST", "git", AgentJson.encodeToString(request))
    override suspend fun update(id: String): GitJob = json("POST", "projects/$id/update", "")

    /** Measures everything, which takes a while with many files. */
    override suspend fun storage(): StorageView = json("GET", "storage", timeout = 120_000)
    override suspend fun cleanUp(request: CleanupRequest) { call("POST", "storage/cleanup", AgentJson.encodeToString(request)) }

    /** Writes an encrypted copy of a server. The agent stops the server for it, and that can take a minute. */
    override suspend fun backup(id: String, password: String, to: OutputStream, onBytes: (Long) -> Unit) =
        save("POST", "projects/$id/backup", AgentJson.encodeToString(BackupRequest(password)), to, onBytes)

    override suspend fun backupGaps(id: String): BackupGaps = json("GET", "projects/$id/backup/contents")

    /** Reads the files of the project, which takes a while on an old phone. */
    override suspend fun bundleContents(id: String): BundleContents = json("GET", "projects/$id/bundle/contents", timeout = 120_000)
    override suspend fun bundle(id: String, to: OutputStream, onBytes: (Long) -> Unit) = save("GET", "projects/$id/bundle", null, to, onBytes)

    override suspend fun confirmRestore(token: String, decision: RestoreDecision): Server =
        json("POST", "restore/$token/confirm", AgentJson.encodeToString(decision), timeout = 120_000)
    override suspend fun cancelRestore(token: String) { call("DELETE", "restore/$token") }

    /** Sends a backup or a bundle. Nothing changes before [confirmRestore]. */
    override suspend fun restore(input: InputStream, password: String, onSent: (Long) -> Unit): RestoreOffer =
        send("restore", input, onSent, { decode(it) }) {
            it.setRequestProperty("X-Password", Base64.getEncoder().encodeToString(password.toByteArray()))
        }

    /** Sends an archive. The agent reads it while it arrives and answers with what it found. */
    override suspend fun upload(input: InputStream, onSent: (Long) -> Unit): ImagesView =
        send("images/uploads", input, onSent, { decode(it) }) {}

    private suspend fun <T> send(
        path: String, input: InputStream, onSent: (Long) -> Unit, receive: (InputStream) -> T, prepare: (HttpURLConnection) -> Unit,
    ): T = coroutineScope {
        val job = coroutineContext.job
        val request: (HttpURLConnection) -> Unit = { connection ->
            prepare(connection)
            connection.setChunkedStreamingMode(64 * 1024)
            connection.outputStream.use { out ->
                val buffer = ByteArray(64 * 1024)
                var sent = 0L
                while (true) {
                    job.ensureActive()
                    val n = input.read(buffer)
                    if (n < 0) break
                    out.write(buffer, 0, n)
                    sent += n
                    onSent(sent)
                }
            }
        }
        call("POST", path, 120_000, request, receive)
    }

    private inline fun <reified T> decode(input: InputStream): T = AgentJson.decodeFromString(input.readBytes().decodeToString())

    private suspend inline fun <reified T> json(method: String, path: String, body: String? = null, timeout: Int = 10_000): T =
        call(method, path, timeout, { connection -> if (body != null) connection.outputStream.use { it.write(body.toByteArray()) } }) { decode<T>(it) }

    private suspend fun save(method: String, path: String, body: String?, to: OutputStream, onBytes: (Long) -> Unit) = coroutineScope {
        val job = coroutineContext.job
        call(method, path, 120_000, { c -> if (body != null) c.outputStream.use { it.write(body.toByteArray()) } }) { input ->
            val buffer = ByteArray(64 * 1024)
            var got = 0L
            while (true) {
                job.ensureActive()
                val n = input.read(buffer) // throws if the agent gave up in the middle
                if (n < 0) break
                to.write(buffer, 0, n)
                got += n
                onBytes(got)
            }
        }
    }

    /** Tells the agent where devices reach this phone, or that they no longer do. */
    override suspend fun setHostAddress(address: String) {
        call("PUT", "host-address", AgentJson.encodeToString(HostAddressReport(address)))
    }

    /** The ports that should be private but that devices can reach now. */
    override suspend fun exposed(id: String): List<Int> = json("GET", "projects/$id/exposed")

    /** The certificate of this phone's authority, to install on other devices. */
    suspend fun authority(): String = call("GET", "ca")

    private suspend fun call(method: String, path: String, body: String? = null): String =
        call(method, path, 10_000) { connection ->
            if (body != null) connection.outputStream.use { it.write(body.toByteArray()) }
        }

    private suspend fun call(
        method: String, path: String, timeout: Int, send: (HttpURLConnection) -> Unit,
    ): String = call(method, path, timeout, send) { it.readBytes().decodeToString() }

    private suspend fun <T> call(
        method: String, path: String, timeout: Int, send: (HttpURLConnection) -> Unit, receive: (InputStream) -> T,
    ): T = withContext(Dispatchers.IO) {
        val secret = token() ?: throw AppFailure(R.string.error_not_installed)
        val trusted = certificate() ?: throw AppFailure(R.string.error_not_installed)
        val url = URL("https://127.0.0.1:$port/v1/$path")
        val connection = url.openConnection(java.net.Proxy.NO_PROXY) as HttpsURLConnection
        connection.sslSocketFactory = sockets(trusted)
        // Cancelling does not interrupt a blocked read or write. Closing the connection does, and tells the agent.
        val watcher = launch {
            try {
                awaitCancellation()
            } finally {
                if (this@withContext.coroutineContext.job.isCancelled) connection.disconnect()
            }
        }
        try {
            connection.requestMethod = method
            connection.connectTimeout = 2_000
            connection.readTimeout = timeout
            connection.setRequestProperty("Authorization", "Bearer $secret")
            if (method == "POST" || method == "PUT") {
                connection.doOutput = true
                connection.setRequestProperty("Content-Type", "application/octet-stream")
                // The agent answers and hangs up early if it refuses an upload: its reason says more than this error.
                try { send(connection) } catch (e: IOException) { runCatching { connection.responseCode }.getOrElse { throw e } }
            }
            val code = connection.responseCode
            if (code >= 400) {
                val text = connection.errorStream?.use { it.readBytes().decodeToString() }.orEmpty()
                val problem = runCatching { AgentJson.decodeFromString<Problem>(text) }.getOrDefault(Problem("error $code"))
                throw AgentRefused(code, problem)
            }
            connection.inputStream.use(receive)
        } catch (e: IllegalArgumentException) {
            throw AppFailure(R.string.error_answer).apply { initCause(e) } // another program on the agent's port
        } catch (e: SSLHandshakeException) {
            ensureActive()
            throw AgentUntrusted().apply { initCause(e) }
        } catch (e: SSLException) {
            ensureActive()
            // Plain text where TLS belongs, from another program. Anything else is an answer that broke off.
            throw if (connection.isTrusted()) e else AgentUntrusted().apply { initCause(e) }
        } catch (e: IOException) {
            ensureActive() // closing the connection makes the call fail, which is not a failure of the agent
            throw e
        } finally {
            watcher.cancel()
            connection.disconnect()
        }
    }

    private var pinned: Pair<String, SSLSocketFactory>? = null

    /** Trusts [pem] and nothing else, not even the authorities of Android. Kept, so that connections are reused. */
    @Synchronized
    private fun sockets(pem: String): SSLSocketFactory {
        pinned?.let { (text, factory) -> if (text == pem) return factory }
        val own = CertificateFactory.getInstance("X.509").generateCertificate(pem.byteInputStream())
        val store = KeyStore.getInstance(KeyStore.getDefaultType()).apply { load(null); setCertificateEntry("agent", own) }
        val trust = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm()).apply { init(store) }
        val context = SSLContext.getInstance("TLS").apply { init(null, trust.trustManagers, null) }
        return context.socketFactory.also { pinned = pem to it }
    }

    /** True once the handshake has succeeded. */
    private fun HttpsURLConnection.isTrusted() = runCatching { serverCertificates }.isSuccess
}
