package app.mobile.ui.servers

import androidx.compose.runtime.remember
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.ui.focus.FocusRequester
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.input.KeyboardType
import androidx.hilt.lifecycle.viewmodel.compose.hiltViewModel
import androidx.lifecycle.SavedStateHandle
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import app.mobile.R
import app.mobile.agent.AgentClient
import app.mobile.agent.EditApi
import app.mobile.agent.Failure
import app.mobile.agent.ImageImporter
import app.mobile.agent.Importer
import app.mobile.agent.failure
import app.mobile.core.Example
import app.mobile.core.GitJob
import app.mobile.core.GitRequest
import app.mobile.core.Language
import app.mobile.core.ServerForm
import app.mobile.core.ServerForm.Field
import app.mobile.ui.common.MainButton
import app.mobile.ui.common.Notice
import app.mobile.ui.common.OutlineButton
import app.mobile.ui.common.PartyCard
import app.mobile.ui.common.PartyPage
import app.mobile.ui.common.Pills
import app.mobile.ui.common.SectionTitle
import app.mobile.ui.common.message
import dagger.hilt.android.lifecycle.HiltViewModel
import java.io.IOException
import javax.inject.Inject
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

enum class EditMode { FORM, TEXT, COMPOSE, GIT }

data class EditState(
    val existing: Boolean = false,
    val mode: EditMode = EditMode.FORM,
    val compose: ComposeForm = ComposeForm(),
    val form: ServerForm = ServerForm(),
    val text: String = "",
    val git: GitForm = GitForm(),
    val job: GitJob? = null,
    val showErrors: Boolean = false,
    /** Counts the saves that did not happen, so that each one leads to the first wrong field. */
    val refused: Int = 0,
    val saving: Boolean = false,
    val error: Failure? = null,
    val savedId: String? = null,
    /** The manifest as the agent has it, or null for a new server and until it has arrived. */
    val loaded: String? = null,
    /** Android ended the app, and some of what was typed was not kept. */
    val lost: Boolean = false,
) {
    /** Something that Save found wrong is still so. */
    val isWrong
        get() = showErrors && when (mode) {
            EditMode.FORM -> form.errors().isNotEmpty()
            EditMode.COMPOSE -> !compose.isComplete
            EditMode.GIT -> !git.request.isComplete
            EditMode.TEXT -> false
        }

    /** Leaving would lose something. */
    val isChanged
        get() = savedId == null && if (existing) {
            loaded != null && text != loaded
        } else {
            form != ServerForm() || text.isNotBlank() || compose.copy(checked = null) != ComposeForm() || git != GitForm()
        }
}

/** Adds a server, or edits the manifest of the one named in the route. */
@HiltViewModel
class EditServerViewModel internal constructor(
    private val saved: SavedStateHandle, private val client: EditApi, private val importer: Importer,
) : ViewModel() {
    @Inject constructor(saved: SavedStateHandle, client: AgentClient, importer: ImageImporter) :
        this(saved, client as EditApi, importer as Importer)

    private val id: String? = saved["id"]
    private val _state = MutableStateFlow(
        saved.restoreEdit(EditState(existing = id != null, mode = if (id != null) EditMode.TEXT else EditMode.FORM)),
    )
    val state = _state.asStateFlow()

    init {
        viewModelScope.launch { _state.collect(saved::keepEdit) }
        if (id != null && _state.value.loaded == null) {
            request {
                val manifest = client.server(id).manifest.orEmpty()
                _state.update { it.copy(text = manifest, loaded = manifest) }
            }
        }
    }

    fun setMode(mode: EditMode) = _state.update {
        // What was filled in is the start of the text.
        val text = if (mode == EditMode.TEXT && it.text.isBlank() && it.form != ServerForm()) it.form.toManifest() else it.text
        it.copy(mode = mode, text = text, error = null, showErrors = false)
    }

    fun setForm(form: ServerForm) = _state.update { it.copy(form = form, error = null) }
    fun setText(text: String) = _state.update { it.copy(text = text, error = null) }

    fun setGit(form: GitForm) = _state.update { it.copy(git = form, error = null) }
    fun setCompose(form: ComposeForm) = _state.update { it.copy(compose = form, error = null) }
    fun setError(text: String) = _state.update { it.copy(error = Failure(reason = text)) }

    /** Waits for the clone, which is a server when it is done. */
    private fun clone(form: GitForm) {
        if (!form.request.isComplete) return showWrong()
        request {
            val job = followGit(client.clone(form.request), client::git) { job -> _state.update { it.copy(job = job) } }
            if (job.state != "failed") _state.update { it.copy(savedId = job.id) }
        }
    }

    /** The poll of [clone] sees the end of it. */
    fun cancelClone() { viewModelScope.launch { try { client.cancelGit() } catch (_: IOException) { } } }

    fun import(file: String) = importer.start(file)

    /** The first tap checks a Compose project, and the second one saves it. */
    private fun saveCompose(form: ComposeForm) {
        if (!form.isComplete) return showWrong()
        request {
            if (form.canSave) {
                val server = client.create(form.draft)
                _state.update { it.copy(savedId = server.id) }
            } else {
                val checked = client.check(form.draft)
                // The texts may have changed meanwhile.
                _state.update { if (it.compose == form) it.copy(compose = form.copy(checked = checked)) else it }
            }
        }
    }

    private fun showWrong() = _state.update { it.copy(showErrors = true, refused = it.refused + 1) }

    fun save() {
        val now = _state.value
        if (now.mode == EditMode.COMPOSE) return saveCompose(now.compose)
        if (now.mode == EditMode.GIT) return clone(now.git)
        if (now.mode == EditMode.FORM && now.form.errors().isNotEmpty()) return showWrong()
        val manifest = if (now.mode == EditMode.TEXT) now.text else now.form.toManifest()
        request {
            val server = if (id == null) client.create(manifest) else client.update(id, manifest)
            _state.update { it.copy(savedId = server.id) }
        }
    }

    private fun request(call: suspend () -> Unit) {
        if (_state.value.saving) return
        _state.update { it.copy(saving = true, error = null) }
        viewModelScope.launch {
            val error = try { call(); null } catch (e: IOException) { e.failure() }
            _state.update { it.copy(saving = false, error = error) }
        }
    }
}

@Composable
fun EditServerScreen(onBack: () -> Unit, onSaved: (String) -> Unit, onImport: () -> Unit, model: EditServerViewModel = hiltViewModel()) {
    val state by model.state.collectAsStateWithLifecycle()
    LaunchedEffect(state.savedId) { state.savedId?.let(onSaved) }
    val pick = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { if (it != null) { model.import(it.toString()); onImport() } }
    EditContent(state, onBack, model::setMode, model::setForm, model::setText, model::setCompose, model::setGit, model::setError, { pick.launch(arrayOf("*/*")) }, model::save, model::cancelClone)
}

@Composable
fun EditContent(
    state: EditState,
    onBack: () -> Unit,
    onMode: (EditMode) -> Unit,
    onForm: (ServerForm) -> Unit,
    onText: (String) -> Unit,
    onCompose: (ComposeForm) -> Unit,
    onGit: (GitForm) -> Unit,
    onError: (String) -> Unit,
    onPick: () -> Unit,
    onSave: () -> Unit,
    onCancelClone: () -> Unit,
) {
    var asking by rememberSaveable { mutableStateOf(false) }
    val leave = { if (state.isChanged) asking = true else onBack() }
    BackHandler(state.isChanged) { leave() }
    if (asking) DiscardDialog({ asking = false; onBack() }) { asking = false }
    // A text field that gets the focus is scrolled into view, and TalkBack reads it with what is wrong.
    val wrongField = remember { FocusRequester() }
    var led by rememberSaveable { mutableIntStateOf(0) }
    LaunchedEffect(state.refused) {
        if (state.refused > led) runCatching { wrongField.requestFocus() }
        led = state.refused
    }
    PartyPage(stringResource(if (state.existing) R.string.edit_title else R.string.add_title), onBack = leave) {
        if (!state.existing) {
            Pills(
                listOf(
                    EditMode.FORM to stringResource(R.string.add_mode_form),
                    EditMode.TEXT to stringResource(R.string.add_mode_text),
                    EditMode.COMPOSE to stringResource(R.string.add_mode_compose),
                    EditMode.GIT to stringResource(R.string.add_mode_git),
                ),
                state.mode, onMode,
            )
        }
        if (state.lost) Notice(stringResource(R.string.draft_lost), error = true)
        val unreadable = stringResource(R.string.compose_unreadable)
        when (state.mode) {
            EditMode.TEXT -> CodeField(state.text, stringResource(R.string.edit_text_label), 10, language = Language.YAML, onChange = onText)
            EditMode.FORM -> {
                Examples(onForm)
                FormFields(state.form, if (state.showErrors) state.form.errors() else emptySet(), wrongField, onForm)
            }
            EditMode.GIT -> { GitFields(state.git, state.showErrors, wrongField, onGit); GitProgress(state.job, onCancelClone) }
            EditMode.COMPOSE -> ComposeFields(state.compose, state.showErrors, wrongField, LocalContext.current, onCompose) { onError(unreadable) }
        }
        state.error?.let { Notice(it.message(), error = true) }
        if (!state.existing) Notice(stringResource(R.string.add_untrusted))
        if (state.isWrong) Notice(stringResource(R.string.form_wrong), error = true)
        val action = if (state.mode == EditMode.COMPOSE && !state.compose.canSave) R.string.action_check else R.string.action_save
        MainButton(stringResource(if (state.mode == EditMode.GIT) R.string.git_get else action), onSave, icon = R.drawable.ic_check, busy = state.saving)
        if (!state.existing) OutlineButton(stringResource(R.string.add_import), onPick, Modifier.fillMaxWidth(), R.drawable.ic_file, enabled = !state.saving)
    }
}

/** What the user fills in to get a project from Git. */
data class GitForm(val name: String = "", val url: String = "", val branch: String = "") {
    val request get() = GitRequest(ServerForm.idFrom(name), name.trim(), url.trim(), branch.trim())
}

@Composable
private fun GitFields(form: GitForm, showErrors: Boolean, wrongField: FocusRequester, onForm: (GitForm) -> Unit) {
    val plain = KeyboardOptions(autoCorrectEnabled = false, keyboardType = KeyboardType.Uri)
    val noName = showErrors && form.request.id.isEmpty()
    val noUrl = showErrors && !form.request.copy(id = "x").isComplete
    Text(stringResource(R.string.git_text), style = MaterialTheme.typography.bodyLarge)
    OutlinedTextField(
        form.name, { onForm(form.copy(name = it)) }, Modifier.fillMaxWidth().focusIf(noName, wrongField), label = { Text(stringResource(R.string.field_name)) },
        supportingText = if (noName) ({ Text(stringResource(R.string.error_name)) }) else null, isError = noName, singleLine = true,
    )
    OutlinedTextField(
        form.url, { onForm(form.copy(url = it)) }, Modifier.fillMaxWidth().focusIf(noUrl && !noName, wrongField), label = { Text(stringResource(R.string.git_url)) },
        supportingText = { Text(stringResource(R.string.git_url_help)) }, isError = noUrl, singleLine = true, keyboardOptions = plain,
    )
    OutlinedTextField(
        form.branch, { onForm(form.copy(branch = it)) }, Modifier.fillMaxWidth(), label = { Text(stringResource(R.string.git_branch)) },
        singleLine = true, keyboardOptions = plain,
    )
}

private val Example.about: Int
    get() = when (this) {
        Example.WEBSITE -> R.string.example_website
        Example.MUSIC -> R.string.example_music
        Example.GIT -> R.string.example_git
        Example.DEBIAN -> R.string.example_debian
    }

/** Fills the form with a server that is known to work. */
@Composable
private fun Examples(onForm: (ServerForm) -> Unit) {
    var open by rememberSaveable { mutableStateOf(false) }
    if (!open) {
        OutlineButton(stringResource(R.string.examples_open), { open = true }, Modifier.fillMaxWidth(), R.drawable.ic_list)
        return
    }
    PartyCard {
        SectionTitle(stringResource(R.string.examples_title))
        Example.entries.forEach { example ->
            Text(stringResource(example.about), style = MaterialTheme.typography.bodySmall)
            OutlineButton(example.form.name, { open = false; onForm(example.form) }, Modifier.fillMaxWidth())
        }
    }
}

@Composable
private fun FormFields(form: ServerForm, errors: Set<Field>, wrongField: FocusRequester, onForm: (ServerForm) -> Unit) {
    // In the order of the screen.
    val first = listOf(Field.NAME, Field.DISTRO, Field.START, Field.PORT, Field.FOLDER, Field.HEALTH).firstOrNull { it in errors }
    @Composable
    fun field(
        value: String,
        label: Int,
        help: Int? = null,
        wrong: Int? = null,
        type: KeyboardType = KeyboardType.Ascii,
        lines: Int = 1,
        at: Field? = null,
        onChange: (String) -> Unit,
    ) {
        val note = wrong ?: help
        OutlinedTextField(
            value, onChange, Modifier.fillMaxWidth().focusIf(at != null && at == first, wrongField),
            label = { Text(stringResource(label)) },
            supportingText = note?.let { { Text(stringResource(it)) } },
            isError = wrong != null,
            keyboardOptions = KeyboardOptions(autoCorrectEnabled = false, keyboardType = type),
            singleLine = lines == 1,
            minLines = lines,
        )
    }
    fun wrong(field: Field, message: Int) = message.takeIf { field in errors }

    field(form.name, R.string.field_name, null, wrong(Field.NAME, R.string.error_name), KeyboardType.Text, at = Field.NAME) { onForm(form.copy(name = it)) }
    Text(stringResource(R.string.field_runs_in), style = MaterialTheme.typography.labelLarge)
    Pills(listOf(false to stringResource(R.string.runs_in_termux), true to stringResource(R.string.runs_in_distro)), form.distro.isNotEmpty()) {
        onForm(form.copy(distro = if (it) form.distro.ifEmpty { "debian:stable" } else ""))
    }
    if (form.distro.isNotEmpty()) {
        field(form.distro, R.string.field_distro, R.string.field_distro_help, wrong(Field.DISTRO, R.string.error_distro), at = Field.DISTRO) { onForm(form.copy(distro = it.ifEmpty { " " })) }
    }
    field(form.start, R.string.field_start, R.string.field_start_help, wrong(Field.START, R.string.error_start), at = Field.START) { onForm(form.copy(start = it)) }
    field(form.port, R.string.field_port, null, wrong(Field.PORT, R.string.error_port), KeyboardType.Number, at = Field.PORT) { onForm(form.copy(port = it)) }
    field(form.folder, R.string.field_folder, R.string.field_folder_help, wrong(Field.FOLDER, R.string.error_folder), at = Field.FOLDER) { onForm(form.copy(folder = it)) }
    field(form.install, R.string.field_install, R.string.field_install_help, lines = 2) { onForm(form.copy(install = it)) }
    Text(stringResource(R.string.field_protocol), style = MaterialTheme.typography.labelLarge)
    Pills(listOf(false to stringResource(R.string.protocol_tcp), true to stringResource(R.string.protocol_udp)), form.udp) { onForm(form.copy(udp = it)) }
    if (!form.udp) {
        field(form.health, R.string.field_health, R.string.field_health_help, wrong(Field.HEALTH, R.string.error_health), at = Field.HEALTH) { onForm(form.copy(health = it)) }
    }
}
