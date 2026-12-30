package app.mobile.ui.servers

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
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
import app.mobile.agent.FilesApi
import app.mobile.agent.failure
import app.mobile.core.Issue
import app.mobile.core.Language
import app.mobile.ui.common.MainButton
import app.mobile.ui.common.Notice
import app.mobile.ui.common.OutlineButton
import app.mobile.ui.common.PartyPage
import app.mobile.ui.common.message
import dagger.hilt.android.lifecycle.HiltViewModel
import java.io.IOException
import javax.inject.Inject
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

data class FilesState(
    val files: List<String> = emptyList(),
    /** The file that is open, or null for the list. */
    val open: String? = null,
    val text: String = "",
    val saved: String = "",
    val busy: Boolean = false,
    /** What the check says after the last change. */
    val issues: List<Issue> = emptyList(),
    val error: Failure? = null,
    /** Android ended the app, and the changes of the open file were not kept. */
    val lost: Boolean = false,
) {
    val isChanged get() = open != null && text != saved
}

/** The text files of a Compose project. */
@HiltViewModel
class FilesViewModel internal constructor(private val saved: SavedStateHandle, private val client: FilesApi) : ViewModel() {
    @Inject constructor(saved: SavedStateHandle, client: AgentClient) : this(saved, client as FilesApi)

    private val id: String = checkNotNull(saved["id"])
    private val _state = MutableStateFlow(FilesState())
    val state = _state.asStateFlow()

    init {
        // Read before the collection below replaces it.
        val draft = saved.fileDraft()
        if (draft?.text != null && draft.saved != null) {
            _state.value = FilesState(open = draft.open, text = draft.text, saved = draft.saved)
        }
        viewModelScope.launch { _state.collect(saved::keepFile) }
        request {
            list()
            if (draft != null && draft.text == null) {
                read(draft.open)
                _state.update { it.copy(lost = draft.lost) }
            }
        }
    }

    private fun reload() = request { list() }

    private suspend fun list() {
        val files = client.files(id)
        val issues = client.server(id).issues
        _state.update { it.copy(files = files, issues = issues) }
    }

    fun open(path: String) = request { read(path) }

    private suspend fun read(path: String) {
        // A file that does not exist yet starts empty.
        val text = try { client.file(id, path) } catch (e: AgentRefused) { if (e.code == 404 && path !in _state.value.files) "" else throw e }
        _state.update { it.copy(open = path, text = text, saved = text, lost = false) }
    }

    fun edit(text: String) = _state.update { it.copy(text = text, error = null) }
    fun close() { _state.update { it.copy(open = null, error = null) }; reload() }

    fun save() = request {
        val now = _state.value
        client.saveFile(id, now.open ?: return@request, now.text)
        _state.update { it.copy(open = null) }
        list()
    }

    fun delete() = request {
        client.deleteFile(id, _state.value.open ?: return@request)
        _state.update { it.copy(open = null) }
        list()
    }

    private fun request(call: suspend () -> Unit) {
        if (_state.value.busy) return
        _state.update { it.copy(busy = true, error = null) }
        viewModelScope.launch {
            val error = try { call(); null } catch (e: IOException) { e.failure() }
            _state.update { it.copy(busy = false, error = error) }
        }
    }
}

@Composable
fun FilesScreen(onBack: () -> Unit, model: FilesViewModel = hiltViewModel()) {
    val state by model.state.collectAsStateWithLifecycle()
    FilesContent(state, onBack, model::open, model::edit, model::close, model::save, model::delete)
}

@Composable
fun FilesContent(
    state: FilesState,
    onBack: () -> Unit,
    onOpen: (String) -> Unit,
    onEdit: (String) -> Unit,
    onClose: () -> Unit,
    onSave: () -> Unit,
    onDelete: () -> Unit,
) {
    var asking by rememberSaveable { mutableStateOf(false) }
    val leave = { if (state.isChanged) asking = true else onClose() }
    BackHandler(state.open != null) { leave() }
    var deleting by rememberSaveable { mutableStateOf(false) }
    if (state.open != null) {
        PartyPage(state.open.substringAfterLast('/'), state.open.takeIf { '/' in it }, leave) {
            state.error?.let { Notice(it.message(), error = true) }
            if (state.lost) Notice(stringResource(R.string.draft_lost), error = true)
            CodeField(state.text, stringResource(R.string.files_content), 12, language = Language.of(state.open), onChange = onEdit)
            Text(stringResource(R.string.files_next_start), style = MaterialTheme.typography.bodySmall)
            MainButton(stringResource(R.string.action_save), onSave, icon = R.drawable.ic_check, busy = state.busy)
            // Not the Compose file, which makes the project, and not one that is not there yet.
            if (state.open != "compose.yaml" && state.open in state.files) {
                OutlineButton(
                    stringResource(R.string.files_delete), { deleting = true }, Modifier.fillMaxWidth(),
                    color = MaterialTheme.colorScheme.error, enabled = !state.busy,
                )
            }
        }
    } else {
        var new by rememberSaveable { mutableStateOf("") }
        PartyPage(stringResource(R.string.files_title), stringResource(R.string.files_subtitle), onBack) {
            state.error?.let { Notice(it.message(), error = true) }
            Issues(state.issues)
            state.files.forEach { path ->
                Surface(shape = MaterialTheme.shapes.large, color = MaterialTheme.colorScheme.surfaceContainer) {
                    Box(Modifier.fillMaxWidth().clickable { onOpen(path) }.heightIn(min = 56.dp).padding(20.dp, 14.dp), Alignment.CenterStart) {
                        Text(path, style = MaterialTheme.typography.titleMedium)
                    }
                }
            }
            OutlinedTextField(
                new, { new = it }, Modifier.fillMaxWidth(),
                label = { Text(stringResource(R.string.files_new)) },
                supportingText = { Text(stringResource(R.string.files_new_help)) },
                singleLine = true,
                keyboardOptions = KeyboardOptions(autoCorrectEnabled = false),
            )
            OutlineButton(
                stringResource(R.string.files_new_action), { onOpen(new.trim()); new = "" }, Modifier.fillMaxWidth(),
                R.drawable.ic_plus, enabled = new.isNotBlank(),
            )
        }
    }
    if (asking) DiscardDialog({ asking = false; onClose() }) { asking = false }
    if (deleting && state.open != null) {
        AlertDialog(
            onDismissRequest = { deleting = false },
            title = { Text(stringResource(R.string.files_delete_title, state.open)) },
            text = { Text(stringResource(R.string.files_delete_text)) },
            confirmButton = {
                TextButton({ deleting = false; onDelete() }) {
                    Text(stringResource(R.string.action_remove), color = MaterialTheme.colorScheme.error)
                }
            },
            dismissButton = { TextButton({ deleting = false }) { Text(stringResource(R.string.action_cancel)) } },
        )
    }
}

/** Asks before what was typed is thrown away. */
@Composable
internal fun DiscardDialog(onDiscard: () -> Unit, onStay: () -> Unit) {
    AlertDialog(
        onDismissRequest = onStay,
        title = { Text(stringResource(R.string.files_unsaved)) },
        text = { Text(stringResource(R.string.files_unsaved_text)) },
        confirmButton = { TextButton(onDiscard) { Text(stringResource(R.string.files_discard)) } },
        dismissButton = { TextButton(onStay) { Text(stringResource(R.string.action_cancel)) } },
    )
}
