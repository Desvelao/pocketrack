package app.mobile.ui.settings

import androidx.appcompat.app.AppCompatDelegate
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.selection.toggleable
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.RadioButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import androidx.core.os.LocaleListCompat
import androidx.hilt.lifecycle.viewmodel.compose.hiltViewModel
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import app.mobile.BuildConfig
import app.mobile.R
import app.mobile.agent.AgentInstaller
import app.mobile.core.AgentStatus
import app.mobile.core.ThemeMode
import app.mobile.data.AppSettings
import app.mobile.ui.common.PartyPage
import app.mobile.ui.common.Pills
import app.mobile.ui.common.SectionTitle
import app.mobile.ui.common.copy
import app.mobile.ui.common.openLink
import dagger.hilt.android.lifecycle.HiltViewModel
import javax.inject.Inject
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.flow
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

@HiltViewModel
class SettingsViewModel @Inject constructor(private val settings: AppSettings, installer: AgentInstaller) : ViewModel() {
    val theme = settings.theme.stateIn(viewModelScope, SharingStarted.WhileSubscribed(5_000), ThemeMode.SYSTEM)
    val agent = flow { while (true) { emit(installer.statusOrNull()); delay(3_000) } }
        .stateIn(viewModelScope, SharingStarted.WhileSubscribed(), null)

    val rememberWakeLock = settings.rememberWakeLock.stateIn(viewModelScope, SharingStarted.WhileSubscribed(5_000), false)

    fun setRememberWakeLock(remember: Boolean) { viewModelScope.launch { settings.setRememberWakeLock(remember) } }

    fun setTheme(mode: ThemeMode) { viewModelScope.launch { settings.setTheme(mode) } }
}

/** Shipped languages by tag, each with its own name. Keep in step with res/xml/locales_config.xml. */
private val languages = listOf("en" to R.string.language_english)

@Composable
fun SettingsScreen(onSetup: () -> Unit, onStorage: () -> Unit, onStatus: () -> Unit, model: SettingsViewModel = hiltViewModel()) {
    val theme by model.theme.collectAsStateWithLifecycle()
    val agent by model.agent.collectAsStateWithLifecycle()
    val rememberWakeLock by model.rememberWakeLock.collectAsStateWithLifecycle()
    var tag by rememberSaveable { mutableStateOf(AppCompatDelegate.getApplicationLocales()[0]?.language.orEmpty()) }
    SettingsContent(theme, model::setTheme, tag, {
        tag = it
        AppCompatDelegate.setApplicationLocales(LocaleListCompat.forLanguageTags(it))
    }, agent, onSetup, onStorage, onStatus, rememberWakeLock, model::setRememberWakeLock)
}

@Composable
fun SettingsContent(
    theme: ThemeMode,
    onTheme: (ThemeMode) -> Unit,
    language: String,
    onLanguage: (String) -> Unit,
    agent: AgentStatus?,
    onSetup: () -> Unit,
    onStorage: () -> Unit,
    onStatus: () -> Unit,
    rememberWakeLock: Boolean,
    onRememberWakeLock: (Boolean) -> Unit,
) {
    val context = LocalContext.current
    var licences by rememberSaveable { mutableStateOf(false) }
    var privacy by rememberSaveable { mutableStateOf(false) }
    var about by rememberSaveable { mutableStateOf(false) }
    PartyPage(stringResource(R.string.settings_title)) {
        SectionTitle(stringResource(R.string.settings_section_phone))
        Panel {
            LinkRow(stringResource(R.string.settings_setup), stringResource(R.string.settings_setup_text), onSetup)
            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
            LinkRow(stringResource(R.string.storage_title), stringResource(R.string.storage_text), onStorage)
            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
            LinkRow(
                stringResource(R.string.settings_agent),
                agent?.let { stringResource(R.string.settings_agent_online, it.version) }
                    ?: stringResource(R.string.settings_agent_offline),
                onStatus,
            )
            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
            Row(
                Modifier.fillMaxWidth().toggleable(rememberWakeLock, role = Role.Switch, onValueChange = onRememberWakeLock)
                    .heightIn(min = 48.dp).padding(18.dp, 12.dp),
                Arrangement.spacedBy(12.dp), Alignment.CenterVertically,
            ) {
                Column(Modifier.weight(1f)) {
                    Text(stringResource(R.string.settings_wake), style = MaterialTheme.typography.labelLarge)
                    Text(
                        stringResource(R.string.settings_wake_text),
                        color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodySmall,
                    )
                }
                Switch(rememberWakeLock, onCheckedChange = null)
            }
        }
        SectionTitle(stringResource(R.string.settings_section_theme))
        Pills(
            listOf(
                ThemeMode.SYSTEM to stringResource(R.string.theme_system),
                ThemeMode.LIGHT to stringResource(R.string.theme_light),
                ThemeMode.DARK to stringResource(R.string.theme_dark),
            ),
            theme, onTheme,
        )
        SectionTitle(stringResource(R.string.settings_section_language))
        Panel(Modifier.selectableGroup()) {
            (listOf("" to R.string.language_system) + languages).forEachIndexed { i, (tag, name) ->
                if (i > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                val on = tag == language
                Row(
                    Modifier.fillMaxWidth().selectable(on, role = Role.RadioButton) { onLanguage(tag) }
                        .heightIn(min = 64.dp).padding(horizontal = 18.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(stringResource(name), Modifier.weight(1f), style = MaterialTheme.typography.bodyLarge)
                    RadioButton(on, onClick = null)
                }
            }
        }
        TextButton({ about = true }, Modifier.align(Alignment.CenterHorizontally).heightIn(min = 48.dp)) {
            Text(
                stringResource(R.string.settings_version, stringResource(R.string.app_name), BuildConfig.VERSION_NAME),
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                style = MaterialTheme.typography.bodySmall,
            )
        }
    }
    if (licences) Licences { licences = false }
    if (privacy) {
        AlertDialog(
            onDismissRequest = { privacy = false },
            title = { Text(stringResource(R.string.about_privacy)) },
            text = { Text(stringResource(R.string.privacy_text), Modifier.verticalScroll(rememberScrollState())) },
            confirmButton = { TextButton({ privacy = false }) { Text(stringResource(R.string.action_dismiss)) } },
        )
    }
    if (about) {
        val linked = BuildConfig.APP_URL.isNotBlank() // a build may have no link
        AlertDialog(
            onDismissRequest = { about = false },
            title = { Text(stringResource(R.string.about_title)) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(stringResource(R.string.app_name), style = MaterialTheme.typography.titleMedium)
                    Text(stringResource(R.string.about_version, BuildConfig.VERSION_NAME, BuildConfig.VERSION_CODE))
                    if (linked) Text(BuildConfig.APP_URL, color = MaterialTheme.colorScheme.primary)
                    TextButton({ about = false; licences = true }, Modifier.heightIn(min = 48.dp)) { Text(stringResource(R.string.about_licences)) }
                    TextButton({ about = false; privacy = true }, Modifier.heightIn(min = 48.dp)) { Text(stringResource(R.string.about_privacy)) }
                }
            },
            confirmButton = {
                if (linked) TextButton({ about = false; context.openLink(BuildConfig.APP_URL) }) { Text(stringResource(R.string.about_open)) }
            },
            dismissButton = {
                Row {
                    if (linked) TextButton({ about = false; context.copy(BuildConfig.APP_URL) }) { Text(stringResource(R.string.about_copy)) }
                    TextButton({ about = false }) { Text(stringResource(R.string.action_cancel)) }
                }
            },
        )
    }
}

/** The licences of everything that the app carries, which the build writes into its assets. */
@Composable
private fun Licences(onClose: () -> Unit) {
    val assets = LocalContext.current.assets
    val paragraphs by produceState(emptyList<String>()) {
        value = withContext(Dispatchers.IO) {
            listOf("notices.txt", "notices-agent.txt").flatMap { name -> assets.open(name).bufferedReader().use { it.readText() }.split("\n\n") }
        }
    }
    AlertDialog(
        onDismissRequest = onClose,
        title = { Text(stringResource(R.string.about_licences)) },
        // In pieces: the whole text at once is too long to lay out.
        text = { LazyColumn(verticalArrangement = Arrangement.spacedBy(8.dp)) { items(paragraphs) { Text(it, style = MaterialTheme.typography.bodySmall) } } },
        confirmButton = { TextButton(onClose) { Text(stringResource(R.string.action_dismiss)) } },
    )
}

@Composable
private fun Panel(modifier: Modifier = Modifier, content: @Composable ColumnScope.() -> Unit) = Surface(
    modifier.fillMaxWidth(), MaterialTheme.shapes.large, MaterialTheme.colorScheme.surfaceContainer,
    border = BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant),
) { Column(content = content) }

@Composable
private fun LinkRow(title: String, subtitle: String, onClick: (() -> Unit)? = null) = Column(
    Modifier.fillMaxWidth().then(if (onClick != null) Modifier.clickable(onClick = onClick) else Modifier)
        .heightIn(min = 48.dp).padding(18.dp, 12.dp),
) {
    Text(title, style = MaterialTheme.typography.labelLarge)
    Text(subtitle, color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodySmall)
}
