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
import app.mobile.agent.Failure
import app.mobile.agent.Power
import app.mobile.data.AppSettings
import dagger.hilt.android.lifecycle.HiltViewModel
import javax.inject.Inject
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

data class WakeState(val waking: Boolean = false, val error: Failure? = null, val off: Boolean = false, val stopped: Boolean = false)

@HiltViewModel
class WakeViewModel @Inject constructor(
    private val power: Power,
    settings: AppSettings,
) : ViewModel() {
    private val _state = MutableStateFlow(WakeState())
    val state = combine(_state, settings.off, settings.agentStopped) { s, off, stopped -> s.copy(off = off, stopped = stopped) }
        .stateIn(viewModelScope, SharingStarted.WhileSubscribed(), WakeState())

    fun wake(onAwake: () -> Unit) {
        if (_state.value.waking) return
        _state.value = WakeState(waking = true)
        viewModelScope.launch {
            val error = if (state.value.off) power.turnOn() else power.startAgent()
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
        val (title, text, action) = when {
            state.off -> Triple(R.string.power_off_title, R.string.power_off_text, R.string.power_turn_on)
            state.stopped -> Triple(R.string.agent_stopped_title, R.string.agent_stopped_text, R.string.agent_start)
            else -> Triple(R.string.agent_offline_title, R.string.error_agent, R.string.agent_wake)
        }
        SectionTitle(stringResource(title))
        Text(stringResource(text), style = MaterialTheme.typography.bodyLarge)
        state.error?.let { Notice(it.message(), error = true) }
        MainButton(stringResource(action), { model.wake(onAwake) }, Modifier.fillMaxWidth(), R.drawable.ic_play, busy = state.waking)
    }
}
