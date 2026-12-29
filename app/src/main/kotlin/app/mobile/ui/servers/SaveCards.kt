package app.mobile.ui.servers

import android.text.format.Formatter
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.hilt.lifecycle.viewmodel.compose.hiltViewModel
import androidx.lifecycle.SavedStateHandle
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import app.mobile.R
import app.mobile.agent.AgentClient
import app.mobile.agent.AgentRefused
import app.mobile.agent.ExportState
import app.mobile.agent.Exporter
import app.mobile.agent.Failure
import app.mobile.agent.SaveApi
import app.mobile.agent.ServerExporter
import app.mobile.agent.failure
import app.mobile.core.BackupGaps
import app.mobile.core.BackupRequest
import app.mobile.core.BundleContents
import app.mobile.core.GitJob
import app.mobile.core.Server
import app.mobile.ui.common.Good
import app.mobile.ui.common.MainButton
import app.mobile.ui.common.Notice
import app.mobile.ui.common.OutlineButton
import app.mobile.ui.common.PartyCard
import app.mobile.ui.common.SectionTitle
import app.mobile.ui.common.message
import app.mobile.ui.images.SecretField
import dagger.hilt.android.lifecycle.HiltViewModel
import java.io.IOException
import java.time.LocalDate
import javax.inject.Inject
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

data class SaveState(
    val contents: BundleContents? = null,
    val gaps: BackupGaps? = null,
    val git: GitJob? = null,
    val error: Failure? = null,
    /**
     * The password of the backup form, null while nobody asked for a backup. Here and not in the screen, which may be made
     * anew while the user chooses the file. Never in the saved state.
     */
    val password: String? = null,
    val again: String = "",
    /** The password was gone when the file had been chosen. */
    val lost: Boolean = false,
)

@HiltViewModel
class SaveViewModel internal constructor(saved: SavedStateHandle, private val client: SaveApi, private val exporter: Exporter) : ViewModel() {
    @Inject constructor(saved: SavedStateHandle, client: AgentClient, exporter: ServerExporter) : this(saved, client as SaveApi, exporter as Exporter)

    val id: String = checkNotNull(saved["id"])
    val export = exporter.state
    private val _state = MutableStateFlow(SaveState())
    val state = _state.asStateFlow()

    fun askBackup() {
        _state.update { it.copy(password = "", again = "", lost = false) }
        lookForGaps()
    }

    fun setPassword(password: String) = _state.update { it.copy(password = password) }
    fun setAgain(again: String) = _state.update { it.copy(again = again) }
    fun closeBackup() = _state.update { it.copy(password = null, again = "") }

    /** [to] is the new file, or null if the user chose none. */
    fun backup(to: String?) {
        if (to == null) return // the form stays as it was
        val password = _state.value.password
        if (password == null) { // Android ended the app meanwhile
            exporter.discard(to) // an empty file would look like a backup
            _state.update { it.copy(lost = true) }
        } else {
            exporter.backup(id, password, to)
            closeBackup()
        }
    }
    fun bundle(to: String) { exporter.bundle(id, to); closeBundle() }
    fun cancel() = exporter.cancel()
    fun dismiss() = exporter.dismiss()

    private fun lookForGaps() = act {
        _state.update { it.copy(gaps = null) }
        val gaps = client.backupGaps(id)
        _state.update { it.copy(gaps = gaps) }
    }

    fun look() = act { val contents = client.bundleContents(id); _state.update { it.copy(contents = contents) } }
    fun closeBundle() = _state.update { it.copy(contents = null) }

    /** Gets the newest files from Git. */
    fun update() {
        viewModelScope.launch {
            val show = { job: GitJob -> _state.update { it.copy(git = job) } }
            try {
                followGit(client.update(id), client::git, show)
            } catch (e: IOException) { // it did not even begin
                show(GitJob(id, "failed", (e as? AgentRefused)?.problem?.error.orEmpty()))
            }
        }
    }

    fun cancelUpdate() { viewModelScope.launch { try { client.cancelGit() } catch (_: IOException) { } } }

    private fun act(call: suspend () -> Unit) {
        viewModelScope.launch {
            _state.update { it.copy(error = null) }
            val error = try { call(); null } catch (e: IOException) { e.failure() }
            _state.update { it.copy(error = error) }
        }
    }
}

/** Backup, bundle and newer files from Git. */
@Composable
fun ColumnScope.SaveCards(server: Server, model: SaveViewModel = hiltViewModel()) {
    val state by model.state.collectAsStateWithLifecycle()
    val export by model.export.collectAsStateWithLifecycle()
    val today = LocalDate.now()
    val saveBackup = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument("application/octet-stream")) { model.backup(it?.toString()) }
    val saveBundle = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument("application/octet-stream")) { uri -> uri?.let { model.bundle(it.toString()) } }
    val mine = export.serverId == server.id
    server.source?.let { source ->
        PartyCard {
            SectionTitle(stringResource(R.string.git_title))
            Text(source.url, style = MaterialTheme.typography.bodyLarge)
            if (source.commit.isNotEmpty()) Text(stringResource(R.string.git_commit, source.commit.take(8)), style = MaterialTheme.typography.bodySmall)
            GitProgress(state.git, model::cancelUpdate)
            OutlineButton(stringResource(R.string.git_update), model::update, Modifier.fillMaxWidth(), R.drawable.ic_restart, enabled = state.git?.isRunning != true)
        }
    }
    PartyCard {
        SectionTitle(stringResource(R.string.save_title))
        state.error?.let { Notice(it.message(), error = true) }
        if (state.lost) Notice(stringResource(R.string.save_backup_lost), error = true)
        when {
            export.running -> Exporting(export, mine, model::cancel)
            mine -> {
                val error = export.error
                if (error == null) Good(stringResource(R.string.save_done)) else Notice(stringResource(R.string.save_failed, error.message()), error = true)
                OutlineButton(stringResource(R.string.save_close), model::dismiss, Modifier.fillMaxWidth())
            }
            state.password != null -> BackupForm(state, model) { saveBackup.launch("${server.id}-$today.backup.age") }
            state.contents != null -> BundleForm(state.contents!!, server.tls, { saveBundle.launch("${server.id}-$today.bundle.tar.gz") }, model::closeBundle)
            else -> {
                Text(stringResource(R.string.save_text), style = MaterialTheme.typography.bodySmall)
                OutlineButton(stringResource(R.string.save_backup), model::askBackup, Modifier.fillMaxWidth(), R.drawable.ic_file)
                if (server.isCompose) OutlineButton(stringResource(R.string.save_bundle), model::look, Modifier.fillMaxWidth(), R.drawable.ic_box)
            }
        }
    }
}

@Composable
private fun ColumnScope.Exporting(export: ExportState, mine: Boolean, onCancel: () -> Unit) {
    if (!mine) { Notice(stringResource(R.string.save_other)); return }
    LinearProgressIndicator(Modifier.fillMaxWidth())
    Text(
        if (export.bytes == 0L) stringResource(R.string.save_waiting)
        else stringResource(R.string.save_progress, Formatter.formatShortFileSize(LocalContext.current, export.bytes)),
        style = MaterialTheme.typography.bodySmall,
    )
    OutlineButton(stringResource(R.string.action_cancel), onCancel, Modifier.fillMaxWidth())
}

@Composable
private fun ColumnScope.BackupForm(state: SaveState, model: SaveViewModel, onSave: () -> Unit) {
    val gaps = state.gaps
    val password = state.password.orEmpty()
    val again = state.again
    Text(stringResource(R.string.save_backup_text), style = MaterialTheme.typography.bodyLarge)
    if (!gaps?.dir.isNullOrEmpty()) Notice(stringResource(R.string.save_backup_no_data, gaps.dir), error = true)
    if (!gaps?.missing.isNullOrEmpty()) Notice(stringResource(R.string.save_backup_missing, gaps.missing.joinToString()), error = true)
    val short = password.length < BackupRequest.MIN_PASSWORD
    SecretField(password, stringResource(R.string.restore_password), stringResource(R.string.save_password_help), password.isNotEmpty() && short, model::setPassword)
    val different = again.isNotEmpty() && again != password
    SecretField(again, stringResource(R.string.save_password_again), if (different) stringResource(R.string.save_password_different) else null, different, model::setAgain)
    if (!short && again == password) MainButton(stringResource(R.string.save_choose_file), onSave)
    OutlineButton(stringResource(R.string.action_cancel), model::closeBackup, Modifier.fillMaxWidth())
}

@Composable
private fun ColumnScope.BundleForm(contents: BundleContents, tls: Boolean, onSave: () -> Unit, onCancel: () -> Unit) {
    Text(stringResource(R.string.save_bundle_text), style = MaterialTheme.typography.bodyLarge)
    Text(stringResource(R.string.save_bundle_files, contents.files.joinToString()), style = MaterialTheme.typography.bodySmall)
    if (contents.images.isNotEmpty()) Text(stringResource(R.string.save_bundle_images, contents.images.joinToString()), style = MaterialTheme.typography.bodySmall)
    Text(stringResource(R.string.save_bundle_volumes), style = MaterialTheme.typography.bodySmall)
    if (tls) Notice(stringResource(R.string.save_bundle_tls))
    if (contents.hidden.isNotEmpty()) Notice(stringResource(R.string.save_bundle_hidden, contents.hidden.joinToString()))
    if (contents.left.isNotEmpty()) Notice(stringResource(R.string.save_bundle_left, contents.left.joinToString()))
    if (contents.leaks.isNotEmpty()) Notice(stringResource(R.string.save_bundle_leaks, contents.leaks.joinToString()), error = true)
    if (contents.writable.isNotEmpty()) Notice(stringResource(R.string.save_bundle_writable, contents.writable.joinToString()), error = true)
    if (contents.leaks.isEmpty() && contents.writable.isEmpty()) {
        MainButton(stringResource(R.string.save_choose_file), onSave)
    } else {
        OutlineButton(stringResource(R.string.save_bundle_anyway), onSave, Modifier.fillMaxWidth(), color = MaterialTheme.colorScheme.error)
    }
    OutlineButton(stringResource(R.string.action_cancel), onCancel, Modifier.fillMaxWidth())
}

@Composable
fun ColumnScope.GitProgress(job: GitJob?, onCancel: () -> Unit) {
    if (job == null || job.isCancelled) return
    if (job.isRunning) {
        LinearProgressIndicator(Modifier.fillMaxWidth())
        Text(stringResource(R.string.git_running), style = MaterialTheme.typography.bodySmall)
        OutlineButton(stringResource(R.string.action_cancel), onCancel, Modifier.fillMaxWidth())
    } else if (job.hasFailed) {
        // Without words of the agent, it is because it did not answer.
        Notice(job.error.ifEmpty { stringResource(R.string.error_agent) }, error = true)
        if (job.log.isNotBlank()) Text(job.log.trim().lines().takeLast(4).joinToString("\n"), style = MaterialTheme.typography.bodySmall)
    } else {
        Good(stringResource(R.string.git_done))
        if (job.kept.isNotEmpty()) Notice(stringResource(R.string.git_kept, job.kept.joinToString()))
    }
}
