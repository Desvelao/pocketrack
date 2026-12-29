package app.mobile.agent

import android.net.Uri
import app.mobile.R
import app.mobile.core.FileKind
import app.mobile.core.ImageChoice
import app.mobile.core.RestoreDecision
import app.mobile.core.RestoreOffer
import java.io.IOException
import java.io.InputStream
import javax.inject.Inject
import javax.inject.Singleton
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.job
import kotlinx.coroutines.launch

data class ImportState(
    val file: String = "",
    val sending: Boolean = false,
    val sent: Long = 0,
    /** 0 if the other app does not say. */
    val total: Long = 0,
    val error: Failure? = null,
    /** The file is a backup, and its password is needed. */
    val needsPassword: Boolean = false,
    val wrongPassword: Boolean = false,
    /** A backup or bundle that was read and waits for the user. */
    val offer: RestoreOffer? = null,
)

/** What screens need of [ImageImporter]. */
interface Importer {
    val state: StateFlow<ImportState>
    /** False if the file was not taken because another one is still on its way. */
    fun start(file: String): Boolean
    fun unlock(password: String)
    fun cancel()
    suspend fun confirm(decision: RestoreDecision): String
}

/**
 * Gives a file to the agent: an image, a backup or a bundle. It belongs to the app and not to a screen, so leaving the
 * screen does not stop it.
 */
@Singleton
class ImageImporter internal constructor(
    private val documents: Documents, private val client: ImportApi, private val scope: CoroutineScope,
) : Importer {
    @Inject constructor(documents: AndroidDocuments, client: AgentClient) :
        this(documents, client, CoroutineScope(SupervisorJob() + Dispatchers.IO))

    private var job: Job? = null
    private var waiting: String? = null
    private val _state = MutableStateFlow(ImportState())
    override val state = _state.asStateFlow()

    /** False if the file was not taken because another one is still on its way. */
    fun start(uri: Uri): Boolean = start(uri.toString())

    @Synchronized
    override fun start(file: String): Boolean {
        if (job?.isActive == true) return false
        val before = _state.value.offer
        run(ImportState(sending = true)) { update ->
            val sent = { bytes: Long -> update { it.copy(sent = bytes) } }
            if (before != null) runCatching { client.cancelRestore(before.token) }
            val (name, size) = documents.describe(file)
            update { it.copy(file = name, total = size) }
            when (read(file) { FileKind.of(beginning(it)) }) {
                FileKind.IMAGE -> read(file) { client.upload(it, sent) }
                FileKind.BUNDLE -> { val offer = read(file) { client.restore(it, "", sent) }; update { it.copy(offer = offer) } }
                FileKind.BACKUP -> update { waiting = file; it.copy(needsPassword = true) }
            }
        }
        return true
    }

    /** Goes on with a backup. */
    @Synchronized
    override fun unlock(password: String) {
        val file = waiting ?: return
        if (job?.isActive == true) return
        run(_state.value.copy(sending = true, sent = 0, needsPassword = false, wrongPassword = false, error = null)) { update ->
            try {
                val offer = read(file) { client.restore(it, password) { bytes -> update { s -> s.copy(sent = bytes) } } }
                update { waiting = null; it.copy(offer = offer) }
            } catch (e: AgentRefused) {
                if (e.code != 403) throw e
                update { it.copy(needsPassword = true, wrongPassword = true) }
            }
        }
    }

    /** Makes the server. The images of a bundle are loaded after it. */
    override suspend fun confirm(decision: RestoreDecision): String {
        val offer = _state.value.offer ?: throw AppFailure(R.string.error_file_gone)
        val server = client.confirmRestore(offer.token, decision)
        _state.value = ImportState()
        if (offer.upload.isNotEmpty()) {
            val view = client.images()
            val found = view.upload?.takeIf { it.id == offer.upload }?.images.orEmpty()
            val choices = found.filter { it.fits && it.names.isNotEmpty() }.map { ImageChoice(it.id, it.names.first()) }
            // Without Docker support, or for another processor, the list of images says what to do.
            if (view.ready && choices.isNotEmpty() && choices.size == found.size) client.confirmUpload(offer.upload, choices)
        }
        return server.id
    }

    /** Forgets the file, also while it is sent. */
    @Synchronized
    override fun cancel() {
        val offer = _state.value.offer
        job?.cancel()
        waiting = null
        _state.value = ImportState()
        if (offer != null) scope.launch { runCatching { client.cancelRestore(offer.token) } }
    }

    /**
     * [work] changes the state only through what it is given: a cancelled import may still be blocked in a read or a
     * call, and must not touch the state of the one that came after it.
     */
    private fun run(begin: ImportState, work: suspend (update: ((ImportState) -> ImportState) -> Unit) -> Unit) {
        _state.value = begin
        job = scope.launch {
            val own = coroutineContext.job
            val update = { change: (ImportState) -> ImportState ->
                // cancel() holds the same lock.
                synchronized(this@ImageImporter) { if (own.isActive) _state.value = change(_state.value) }
            }
            val error = try {
                work(update)
                null
            } catch (e: CancellationException) {
                throw e
            } catch (e: IOException) {
                e.failure(R.string.error_import)
            } catch (_: SecurityException) {
                Failure(R.string.error_file_forbidden)
            }
            update { it.copy(sending = false, error = error) }
        }
    }

    private inline fun <T> read(file: String, use: (InputStream) -> T): T = documents.read(file).use(use)

    private fun beginning(input: InputStream): ByteArray {
        val buffer = ByteArray(FileKind.START)
        var n = 0
        while (n < buffer.size) {
            val read = input.read(buffer, n, buffer.size - n)
            if (read < 0) break
            n += read
        }
        return buffer.copyOf(n)
    }
}
