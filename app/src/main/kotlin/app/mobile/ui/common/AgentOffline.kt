package app.mobile.ui.common

import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.hilt.lifecycle.viewmodel.compose.hiltViewModel
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import app.mobile.R
import app.mobile.agent.AgentInstaller
import app.mobile.agent.Failure
import app.mobile.agent.failure
import dagger.hilt.android.lifecycle.HiltViewModel
import java.io.IOException
import javax.inject.Inject
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

data class WakeState(val waking: Boolean = false, val error: Failure? = null)

@HiltViewModel
class WakeViewModel @Inject constructor(private val installer: AgentInstaller) : ViewModel() {
    private val _state = MutableStateFlow(WakeState())
    val state = _state.asStateFlow()

    fun wake(onAwake: () -> Unit) {
        if (_state.value.waking) return
        _state.value = WakeState(waking = true)
        viewModelScope.launch {
            val error = try { installer.wake(); null } catch (e: IOException) { e.failure() }
            _state.update { WakeState(error = error) }
            if (error == null) onAwake()
        }
    }
}

/** Says that the agent does not answer and wakes it, on the screens that cannot do anything without it. */
@Composable
fun AgentOffline(onAwake: () -> Unit = {}, model: WakeViewModel = hiltViewModel()) {
    val state by model.state.collectAsStateWithLifecycle()
    PartyCard {
        SectionTitle(stringResource(R.string.agent_offline_title))
        Text(stringResource(R.string.error_agent), style = MaterialTheme.typography.bodyLarge)
        state.error?.let { Notice(it.message(), error = true) }
        MainButton(stringResource(R.string.agent_wake), { model.wake(onAwake) }, Modifier.fillMaxWidth(), R.drawable.ic_play, busy = state.waking)
    }
}
