package app.mobile.ui.images

import android.text.format.Formatter
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Checkbox
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.listSaver
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.snapshots.SnapshotStateMap
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import androidx.hilt.lifecycle.viewmodel.compose.hiltViewModel
import androidx.lifecycle.SavedStateHandle
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import app.mobile.R
import app.mobile.agent.AgentClient
import app.mobile.agent.Failure
import app.mobile.agent.ImageImporter
import app.mobile.agent.ImagesApi
import app.mobile.agent.ImportState
import app.mobile.agent.Importer
import app.mobile.agent.failure
import app.mobile.core.DockerImage
import app.mobile.core.DownloadRequest
import app.mobile.core.FoundImage
import app.mobile.core.ImageChoice
import app.mobile.core.ImageJob
import app.mobile.core.ImageUpload
import app.mobile.core.ImagesView
import app.mobile.core.ImportEffect
import app.mobile.core.PushCode
import app.mobile.core.RestoreDecision
import app.mobile.core.Server
import app.mobile.ui.common.AgentOffline
import app.mobile.ui.common.MainButton
import app.mobile.ui.common.Notice
import app.mobile.ui.common.OutlineButton
import app.mobile.ui.common.PartyCard
import app.mobile.ui.common.PartyPage
import app.mobile.ui.common.SectionTitle
import app.mobile.ui.common.message
import dagger.hilt.android.lifecycle.HiltViewModel
import java.io.IOException
import java.time.Clock
import java.time.Instant
import javax.inject.Inject
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.flow
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

data class ImagesState(
    val loading: Boolean = true,
    /** Null if the agent does not answer. */
    val view: ImagesView? = null,
    val sending: ImportState = ImportState(),
    /** Servers that run another build than the one that has the name now. */
    val outdated: List<Server> = emptyList(),
    val code: PushCode? = null,
    val confirming: Boolean = false,
    val error: Failure? = null,
    /** The download form, or null while it is closed. */
    val form: DownloadForm? = null,
)

/** What is filled in to get an image from a registry. It stays until the agent has the image. */
data class DownloadForm(
    val name: String = "",
    val user: String = "",
    /** Never in the saved state. */
    val token: String = "",
    /** The agent took the request, and the job says how it ends. */
    val sent: Boolean = false,
)

@HiltViewModel
class ImagesViewModel internal constructor(
    private val saved: SavedStateHandle, private val client: ImagesApi, private val importer: Importer, private val clock: Clock,
) : ViewModel() {
    @Inject constructor(saved: SavedStateHandle, client: AgentClient, importer: ImageImporter) :
        this(saved, client as ImagesApi, importer as Importer, Clock.systemUTC())

    /** Private values of a bundle that waits. They stay while the screen is made anew. */
    val secrets = mutableStateMapOf<String, String>()

    private val form = MutableStateFlow(
        saved.get<String>("download.name")?.let { DownloadForm(it, saved.get<String>("download.user").orEmpty()) },
    )
    private val error = MutableStateFlow<Failure?>(null)
    private val code = MutableStateFlow<PushCode?>(null)
    private val polled = flow {
        while (true) {
            emit(
                try {
                    // Before the question: an answer that was on its way may still tell of the job before.
                    val sent = form.value?.sent == true
                    val view = client.images()
                    if (view.upload != null) code.value = null // it was used
                    val job = view.job
                    if (sent && job?.kind == "download" && !job.isRunning) {
                        if (job.hasFailed) form.update { it?.copy(sent = false) } else setForm(null)
                    }
                    ImagesState(loading = false, view = view, outdated = client.servers().filter { it.isOutdated })
                } catch (_: IOException) {
                    ImagesState(loading = false)
                },
            )
            delay(1_000)
        }
    }
    private val confirming = MutableStateFlow(false)
    val state = combine(polled, importer.state, code, confirming, error) { s, sending, c, busy, e ->
        s.copy(sending = sending, code = c?.takeIf { Instant.parse(it.expires) > clock.instant() }, confirming = busy, error = e)
    }
        .combine(form) { s, f -> s.copy(form = f) }
        .stateIn(viewModelScope, SharingStarted.WhileSubscribed(), ImagesState())

    fun import(file: String) = importer.start(file)
    fun cancelSending() { secrets.clear(); importer.cancel() }
    fun install() = act { client.installDocker() }
    fun confirm(id: String, choices: List<ImageChoice>) = act { client.confirmUpload(id, choices) }
    fun cancel(id: String) = act { client.cancelUpload(id) }
    fun delete(id: String) = act { client.deleteImage(id) }
    fun rollBack(id: String) = act { client.rollBack(id) }
    fun restart(id: String) = act { client.restart(id) }
    fun setForm(new: DownloadForm?) {
        form.value = new
        saved["download.name"] = new?.name
        saved["download.user"] = new?.user
    }

    fun download(request: DownloadRequest) = act {
        client.download(request)
        form.update { it?.copy(sent = true) }
    }
    fun cancelDownload() = act { client.cancelDownload() }
    fun dismissJob() = act { client.dismissJob() }
    fun forget(host: String) = act { client.forgetRegistry(host) }
    fun makeCode() = act { code.value = client.pushCode() }
    fun endCode() = act { code.value = null; client.endPushCode() }
    fun unlock(password: String) = importer.unlock(password)

    fun restore(decision: RestoreDecision, onDone: (String) -> Unit) = act {
        confirming.value = true
        try { onDone(importer.confirm(decision)) } finally { confirming.value = false }
    }

    private fun act(call: suspend () -> Unit) {
        viewModelScope.launch { error.value = try { call(); null } catch (e: IOException) { e.failure() } }
    }
}

@Composable
fun ImagesScreen(onServer: (String) -> Unit, model: ImagesViewModel = hiltViewModel()) {
    val state by model.state.collectAsStateWithLifecycle()
    // Every type: file managers do not agree on one for .tar.gz.
    val pick = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri -> uri?.let { model.import(it.toString()) } }
    ImagesContent(
        state, { pick.launch(arrayOf("*/*")) }, model::cancelSending, model::install, model::confirm, model::cancel, model::delete,
        model::rollBack, model::restart, onServer, model::download, model::cancelDownload, model::forget, model::makeCode, model::endCode,
        model::unlock, { model.restore(it, onServer) }, model::setForm, model.secrets, model::dismissJob,
    )
}

@Composable
fun ImagesContent(
    state: ImagesState,
    onPick: () -> Unit,
    onCancelSending: () -> Unit,
    onInstall: () -> Unit,
    onConfirm: (String, List<ImageChoice>) -> Unit,
    onCancel: (String) -> Unit,
    onDelete: (String) -> Unit,
    onRollBack: (String) -> Unit,
    onRestart: (String) -> Unit,
    onServer: (String) -> Unit,
    onDownload: (DownloadRequest) -> Unit,
    onCancelDownload: () -> Unit,
    onForget: (String) -> Unit,
    onCode: () -> Unit,
    onEndCode: () -> Unit,
    onUnlock: (String) -> Unit,
    onRestore: (RestoreDecision) -> Unit,
    onForm: (DownloadForm?) -> Unit,
    secrets: MutableMap<String, String>,
    onDismissJob: () -> Unit,
) {
    val view = state.view
    val job = view?.job
    val busy = state.sending.sending || job?.isRunning == true
    var asking by rememberSaveable { mutableStateOf<String?>(null) } // the image that may be removed
    var returning by rememberSaveable { mutableStateOf<String?>(null) }
    val deciding = state.sending.needsPassword || state.sending.offer != null
    val upload = view?.upload?.takeIf { job?.isRunning != true }
    PartyPage(stringResource(R.string.images_title), stringResource(R.string.images_subtitle), headerContent = {
        if (view != null && !busy && upload == null && !deciding) {
            MainButton(stringResource(R.string.images_import), onPick, icon = R.drawable.ic_plus)
        }
    }) {
        state.error?.let { Notice(it.message(), error = true) }
        if (state.sending.sending) Sending(state.sending, onCancelSending)
        state.sending.error?.let {
            Notice(stringResource(R.string.images_send_failed, it.message()), error = true)
            OutlineButton(stringResource(R.string.action_dismiss), onCancelSending, Modifier.fillMaxWidth())
        }
        if (state.sending.needsPassword) PasswordCard(state.sending.file, state.sending.wrongPassword, onUnlock, onCancelSending)
        state.sending.offer?.let { OfferCard(it, state.confirming, secrets, onRestore, onCancelSending) }
        if (view == null) {
            if (!state.loading) AgentOffline()
            return@PartyPage
        }
        // A new file makes an old failure uninteresting.
        // What the user cancelled is no failure to report.
        if (job != null && (job.isRunning || job.hasFailed && !job.isCancelled && upload == null && !state.sending.sending)) {
            JobCard(job, view.upload, onCancel, onCancelDownload, onDismissJob)
        }
        state.outdated.forEach { server -> OutdatedCard(server, { onServer(server.id) }) { onRestart(server.id) } }
        if (!view.ready && job?.isRunning != true) {
            PartyCard {
                SectionTitle(stringResource(R.string.images_setup))
                Text(stringResource(R.string.images_setup_text), style = MaterialTheme.typography.bodyLarge)
                MainButton(stringResource(R.string.images_setup_action), onInstall)
            }
        }
        if (upload != null && state.sending.offer == null) UploadCard(upload, view.images, view.ready, onConfirm, onCancel)
        if (view.images.isEmpty()) {
            if (view.ready && upload == null && !busy) {
                PartyCard { Text(stringResource(R.string.images_empty), style = MaterialTheme.typography.bodyLarge) }
            }
        } else {
            SectionTitle(stringResource(R.string.images_list))
            view.images.forEach { ImageCard(it, !busy, { returning = it.id }) { asking = it.id } }
        }
        if (!busy && upload == null && !deciding) {
            if (state.form != null) {
                DownloadCard(view.registries, state.form, onForm, onDownload, onForget)
            } else {
                OutlineButton(stringResource(R.string.download_open), { onForm(DownloadForm()) }, Modifier.fillMaxWidth(), R.drawable.ic_box)
            }
            if (state.code != null) PushCard(state.code, onEndCode)
            else OutlineButton(stringResource(R.string.push_open), onCode, Modifier.fillMaxWidth(), R.drawable.ic_open)
        }
    }
    view?.images?.find { it.id == returning }?.let { image ->
        AlertDialog(
            onDismissRequest = { returning = null },
            title = { Text(stringResource(R.string.rollback_title, image.was.joinToString())) },
            text = { Text(stringResource(R.string.rollback_text)) },
            confirmButton = { TextButton({ returning = null; onRollBack(image.id) }) { Text(stringResource(R.string.rollback_action)) } },
            dismissButton = { TextButton({ returning = null }) { Text(stringResource(R.string.action_cancel)) } },
        )
    }
    view?.images?.find { it.id == asking }?.let { image ->
        AlertDialog(
            onDismissRequest = { asking = null },
            title = { Text(stringResource(R.string.images_delete_title, image.title())) },
            text = { Text(stringResource(R.string.images_delete_text)) },
            confirmButton = {
                TextButton({ asking = null; onDelete(image.id) }) {
                    Text(stringResource(R.string.action_remove), color = MaterialTheme.colorScheme.error)
                }
            },
            dismissButton = { TextButton({ asking = null }) { Text(stringResource(R.string.action_cancel)) } },
        )
    }
}

@Composable
private fun size(bytes: Long): String = Formatter.formatShortFileSize(LocalContext.current, bytes)

@Composable
private fun DockerImage.title() = names.joinToString().ifEmpty {
    if (was.isEmpty()) stringResource(R.string.images_unnamed, id.take(12)) else stringResource(R.string.storage_older, was.joinToString())
}

@Composable
private fun Sending(state: ImportState, onCancel: () -> Unit) = PartyCard {
    SectionTitle(stringResource(R.string.images_reading))
    if (state.file.isNotEmpty()) Text(state.file, style = MaterialTheme.typography.bodyLarge)
    if (state.total > 0) {
        LinearProgressIndicator({ (state.sent.toFloat() / state.total).coerceIn(0f, 1f) }, Modifier.fillMaxWidth())
        Text(stringResource(R.string.images_progress, size(state.sent), size(state.total)), style = MaterialTheme.typography.bodySmall)
    } else {
        LinearProgressIndicator(Modifier.fillMaxWidth())
    }
    OutlineButton(stringResource(R.string.action_cancel), onCancel, Modifier.fillMaxWidth())
}

@Composable
private fun JobCard(
    job: ImageJob, upload: ImageUpload?, onCancel: (String) -> Unit, onCancelDownload: () -> Unit, onDismiss: () -> Unit,
) = PartyCard {
    val title = when (job.kind) {
        "setup" -> R.string.images_job_setup
        "delete" -> R.string.images_job_delete
        "download" -> R.string.images_job_download
        else -> R.string.images_job_import
    }
    SectionTitle(stringResource(title))
    if (job.name.isNotEmpty()) Text(job.name, style = MaterialTheme.typography.bodyLarge)
    if (job.isRunning && job.total > 0) {
        LinearProgressIndicator({ (job.bytes.toFloat() / job.total).coerceIn(0f, 1f) }, Modifier.fillMaxWidth())
        Text(stringResource(R.string.images_progress, size(job.bytes), size(job.total)), style = MaterialTheme.typography.bodySmall)
    } else if (job.isRunning) LinearProgressIndicator(Modifier.fillMaxWidth()) else Notice(job.error, error = true)
    if (job.log.isNotBlank()) {
        SelectionContainer {
            Text(job.log.trimEnd().lines().takeLast(6).joinToString("\n"), style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace))
        }
    }
    if (job.hasFailed) OutlineButton(stringResource(R.string.action_dismiss), onDismiss, Modifier.fillMaxWidth())
    if (job.isRunning && job.kind == "download") {
        OutlineButton(stringResource(R.string.action_cancel), onCancelDownload, Modifier.fillMaxWidth())
    }
    if (job.isRunning && job.kind == "import" && upload != null) {
        OutlineButton(stringResource(R.string.action_cancel), { onCancel(upload.id) }, Modifier.fillMaxWidth())
    }
}

/** Keeps a map by image over a rotation. */
@Suppress("UNCHECKED_CAST")
private fun <V : Any> stateMapSaver() = listSaver<SnapshotStateMap<String, V>, Any>(
    save = { map -> map.flatMap { listOf(it.key, it.value) } },
    restore = { saved -> mutableStateMapOf<String, V>().apply { saved.chunked(2).forEach { put(it[0] as String, it[1] as V) } } },
)

@Composable
private fun UploadCard(upload: ImageUpload, known: List<DockerImage>, ready: Boolean, onConfirm: (String, List<ImageChoice>) -> Unit, onCancel: (String) -> Unit) = PartyCard {
    val usable = upload.images.filter { it.fits }
    val names = rememberSaveable(upload.id, saver = stateMapSaver<String>()) {
        mutableStateMapOf<String, String>().apply { usable.forEach { put(it.id, it.names.firstOrNull().orEmpty()) } }
    }
    val chosen = rememberSaveable(upload.id, saver = stateMapSaver<Boolean>()) {
        mutableStateMapOf<String, Boolean>().apply { usable.forEach { put(it.id, true) } }
    }
    SectionTitle(stringResource(R.string.images_found))
    upload.images.forEach { image ->
        FoundRow(image, known, chosen[image.id] == true, names[image.id].orEmpty(), usable.size > 1, { chosen[image.id] = it }, { names[image.id] = it })
    }
    if (usable.isNotEmpty()) {
        Notice(stringResource(R.string.images_untrusted))
        val choices = usable.filter { chosen[it.id] == true }.map { ImageChoice(it.id, names[it.id].orEmpty().trim()) }
        if (ready && choices.isNotEmpty() && choices.none { it.name.isEmpty() }) {
            MainButton(stringResource(R.string.images_confirm), { onConfirm(upload.id, choices) }, icon = R.drawable.ic_check)
        }
    }
    OutlineButton(stringResource(R.string.action_cancel), { onCancel(upload.id) }, Modifier.fillMaxWidth())
}

@Composable
private fun FoundRow(image: FoundImage, known: List<DockerImage>, on: Boolean, name: String, several: Boolean, onChoose: (Boolean) -> Unit, onName: (String) -> Unit) {
    if (!image.fits) {
        Text(image.names.joinToString().ifEmpty { image.id.take(12) }, style = MaterialTheme.typography.titleMedium)
        Notice(stringResource(R.string.images_wrong_arch, image.arch), error = true)
        return
    }
    if (several) {
        Row(
            Modifier.fillMaxWidth().heightIn(min = 48.dp).toggleable(on, role = Role.Checkbox, onValueChange = onChoose),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Checkbox(on, onCheckedChange = null)
            Text(image.names.firstOrNull() ?: image.id.take(12), style = MaterialTheme.typography.titleMedium)
        }
    }
    if (on) {
        OutlinedTextField(
            name, onName, Modifier.fillMaxWidth(),
            label = { Text(stringResource(R.string.images_name)) },
            supportingText = { Text(stringResource(R.string.images_name_help)) },
            isError = name.isBlank(),
            singleLine = true,
            keyboardOptions = KeyboardOptions(autoCorrectEnabled = false),
        )
        Effect(ImportEffect.of(image.id, name, known), onName)
    }
    Text(stringResource(R.string.images_details, image.arch, size(image.size)), style = MaterialTheme.typography.bodySmall)
}

/** Says what the import will do, before it is too late to choose another name. */
@Composable
private fun Effect(effect: ImportEffect, onName: (String) -> Unit) = when (effect) {
    ImportEffect.Known -> Notice(stringResource(R.string.images_effect_known))
    is ImportEffect.Replaces -> Notice(stringResource(R.string.images_effect_replaces, effect.servers.joinToString()))
    is ImportEffect.Suggests -> effect.names.forEach {
        OutlineButton(stringResource(R.string.images_effect_use, it), { onName(it) }, Modifier.fillMaxWidth())
    }
    ImportEffect.Nothing -> Unit
}

@Composable
private fun ImageCard(image: DockerImage, enabled: Boolean, onRollBack: () -> Unit, onDelete: () -> Unit) = PartyCard {
    Column {
        Text(image.title(), style = MaterialTheme.typography.titleMedium)
        Text(
            size(image.size) + if (image.usedBy.isEmpty()) "" else " · " + stringResource(R.string.images_used, image.usedBy.joinToString()),
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            style = MaterialTheme.typography.bodySmall,
        )
    }
    if (image.was.isNotEmpty()) {
        OutlineButton(stringResource(R.string.rollback_action), onRollBack, Modifier.fillMaxWidth(), R.drawable.ic_restart, enabled = enabled)
    }
    if (image.usedBy.isEmpty()) {
        OutlineButton(
            stringResource(R.string.action_remove), onDelete, Modifier.fillMaxWidth(),
            color = MaterialTheme.colorScheme.error, enabled = enabled,
        )
    }
}
