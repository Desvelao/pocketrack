package app.mobile.ui.settings

import android.text.format.Formatter
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.hilt.lifecycle.viewmodel.compose.hiltViewModel
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import app.mobile.R
import app.mobile.agent.AgentClient
import app.mobile.agent.AppFailure
import app.mobile.agent.Failure
import app.mobile.agent.StorageApi
import app.mobile.agent.failure
import app.mobile.agent.isNoAnswer
import app.mobile.core.CleanupRequest
import app.mobile.core.StorageView
import app.mobile.ui.common.AgentOffline
import app.mobile.ui.common.MainButton
import app.mobile.ui.common.Notice
import app.mobile.ui.common.OutlineButton
import app.mobile.ui.common.PartyCard
import app.mobile.ui.common.PartyPage
import app.mobile.ui.common.SectionTitle
import app.mobile.ui.common.message
import app.mobile.ui.theme.Party
import dagger.hilt.android.lifecycle.HiltViewModel
import java.io.IOException
import javax.inject.Inject
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

data class StorageState(val view: StorageView? = null, val free: Long = 0, val busy: Boolean = true, val error: Failure? = null, val offline: Boolean = false)

@HiltViewModel
class StorageViewModel internal constructor(private val client: StorageApi) : ViewModel() {
    @Inject constructor(client: AgentClient) : this(client as StorageApi)

    private val _state = MutableStateFlow(StorageState())
    val state = _state.asStateFlow()

    init { reload() }

    fun reload() { work { measure() } }

    private suspend fun measure() {
        val view = client.storage()
        val free = client.status().diskFree
        _state.update { it.copy(view = view, free = free) }
    }

    /** Deletes what the user has seen, and nothing that appeared later. */
    fun cleanUp(seen: StorageView) = work {
        client.cleanUp(CleanupRequest(seen.images.map { it.id }, seen.containers.map { it.name }))
        var job = client.images().job
        while (job?.isRunning == true) {
            delay(500)
            job = client.images().job
        }
        delay(1_500) // containers go one after the other
        measure()
        // The rest of the list is still there, and this says why.
        job?.takeIf { seen.images.isNotEmpty() && it.kind == "delete" && it.hasFailed }?.let { throw AppFailure(R.string.error_cleanup, it.error) }
    }

    private fun work(call: suspend () -> Unit) {
        viewModelScope.launch {
            _state.update { it.copy(busy = true, error = null, offline = false) }
            var offline = false
            val error = try { call(); null } catch (e: IOException) { offline = e.isNoAnswer; e.failure() }
            _state.update { it.copy(busy = false, error = error.takeUnless { offline }, offline = offline) }
        }
    }
}

@Composable
fun StorageScreen(onBack: () -> Unit, model: StorageViewModel = hiltViewModel()) {
    val state by model.state.collectAsStateWithLifecycle()
    StorageContent(state, onBack, model::cleanUp, model::reload)
}

@Composable
fun StorageContent(state: StorageState, onBack: () -> Unit, onCleanUp: (StorageView) -> Unit, onRetry: () -> Unit) {
    val context = LocalContext.current
    fun size(bytes: Long) = Formatter.formatShortFileSize(context, bytes)
    var asking by rememberSaveable { mutableStateOf(false) }
    val view = state.view
    val subtitle = if (view == null) null else stringResource(R.string.servers_disk, size(state.free))
    PartyPage(stringResource(R.string.storage_title), subtitle, onBack, headerContent = {
        if (state.busy) LinearProgressIndicator(Modifier.fillMaxWidth(), Party.onHeader, Party.headerTrack)
    }) {
        state.error?.let { Notice(it.message(), error = true) }
        if (state.offline) AgentOffline(onRetry)
        if (view == null) {
            if (!state.busy) OutlineButton(stringResource(R.string.action_retry), onRetry, Modifier.fillMaxWidth(), R.drawable.ic_restart)
            return@PartyPage
        }
        val images = view.images.sumOf { it.size }
        val containers = view.containers.sumOf { it.size }
        PartyCard {
            SectionTitle(stringResource(R.string.storage_unused))
            if (view.images.isEmpty() && view.containers.isEmpty()) {
                Text(stringResource(R.string.storage_nothing), style = MaterialTheme.typography.bodyLarge)
            } else {
                view.images.forEach { image ->
                    val name = image.names.joinToString().ifEmpty { stringResource(R.string.storage_older, image.was.joinToString().ifEmpty { image.id.take(12) }) }
                    Text(stringResource(R.string.storage_line, name, size(image.size)), style = MaterialTheme.typography.bodyLarge)
                }
                if (view.containers.isNotEmpty()) {
                    Text(stringResource(R.string.storage_line, stringResource(R.string.storage_containers), size(containers)), style = MaterialTheme.typography.bodyLarge)
                }
                MainButton(stringResource(R.string.storage_clean, size(images + containers)), { asking = true }, busy = state.busy)
            }
        }
        if (view.servers.isNotEmpty()) SectionTitle(stringResource(R.string.servers_list))
        view.servers.forEach {
            PartyCard {
                Text(it.name, style = MaterialTheme.typography.titleMedium)
                Text(
                    stringResource(R.string.storage_server, size(it.files), size(it.containers), size(it.logs)),
                    color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodySmall,
                )
            }
        }
    }
    if (asking && view != null) {
        AlertDialog(
            onDismissRequest = { asking = false },
            title = { Text(stringResource(R.string.storage_ask)) },
            text = { Text(stringResource(R.string.storage_ask_text)) },
            confirmButton = {
                TextButton({ asking = false; onCleanUp(view) }) { Text(stringResource(R.string.action_remove), color = MaterialTheme.colorScheme.error) }
            },
            dismissButton = { TextButton({ asking = false }) { Text(stringResource(R.string.action_cancel)) } },
        )
    }
}
