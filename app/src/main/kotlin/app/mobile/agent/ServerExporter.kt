package app.mobile.agent

import app.mobile.R
import java.io.IOException
import java.io.OutputStream
import javax.inject.Inject
import javax.inject.Singleton
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

data class ExportState(
    /** The server of the current or the last file, or null. */
    val serverId: String? = null,
    val running: Boolean = false,
    val bytes: Long = 0,
    val error: Failure? = null,
)

/** What screens need of [ServerExporter]. */
interface Exporter {
    val state: StateFlow<ExportState>
    fun backup(id: String, password: String, to: String)
    fun bundle(id: String, to: String)
    fun cancel()
    fun dismiss()
    /** Deletes a file that nothing will be written into. */
    fun discard(file: String)
}

/** Writes a backup or a bundle into a file that the user chose. A file that is not complete is deleted. */
@Singleton
class ServerExporter internal constructor(
    private val documents: Documents, private val client: ExportApi, private val scope: CoroutineScope,
) : Exporter {
    @Inject constructor(documents: AndroidDocuments, client: AgentClient) :
        this(documents, client, CoroutineScope(SupervisorJob() + Dispatchers.IO))

    private var job: Job? = null
    private val _state = MutableStateFlow(ExportState())
    override val state = _state.asStateFlow()

    override fun backup(id: String, password: String, to: String) = start(id, to) { client.backup(id, password, it, ::count) }
    override fun bundle(id: String, to: String) = start(id, to) { client.bundle(id, it, ::count) }
    override fun discard(file: String) { scope.launch { runCatching { documents.delete(file) } } }

    /** The screen says it at once; the file is deleted when the request has ended. */
    @Synchronized
    override fun cancel() {
        job?.cancel()
        _state.update { if (it.running) ExportState() else it }
    }

    /** The user has seen how it ended. */
    override fun dismiss() = _state.update { if (it.running) it else ExportState() }

    private fun count(bytes: Long) = _state.update { it.copy(bytes = bytes) }

    @Synchronized
    private fun start(id: String, to: String, write: suspend (OutputStream) -> Unit) {
        if (job?.isActive == true) return
        _state.value = ExportState(id, running = true)
        job = scope.launch {
            var complete = false
            try {
                documents.write(to).use { write(it) }
                complete = true
                _state.update { it.copy(running = false) }
            } catch (e: CancellationException) {
                throw e // cancel() has reset the state, which may be that of the next file by now
            } catch (e: IOException) {
                ensureActive()
                _state.update { it.copy(running = false, error = e.failure(R.string.error_export)) }
            } catch (_: SecurityException) {
                _state.update { it.copy(running = false, error = Failure(R.string.error_export)) }
            } finally {
                if (!complete) runCatching { documents.delete(to) }
            }
        }
    }
}
