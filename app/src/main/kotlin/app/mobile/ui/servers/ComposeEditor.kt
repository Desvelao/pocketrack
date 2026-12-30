package app.mobile.ui.servers

import android.content.Context
import android.net.Uri
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.KeyboardCapitalization
import app.mobile.R
import app.mobile.core.ComposeDraft
import app.mobile.core.Issue
import app.mobile.core.Language
import app.mobile.core.Server
import app.mobile.core.ServerForm
import app.mobile.ui.common.IconText
import app.mobile.ui.common.Notice
import app.mobile.ui.common.OutlineButton
import app.mobile.ui.common.rememberHighlighting
import java.nio.ByteBuffer
import java.nio.charset.CharacterCodingException
import java.nio.charset.StandardCharsets
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

data class ComposeForm(
    val name: String = "",
    val compose: String = "",
    val env: String = "",
    /** What the agent said about exactly these texts. */
    val checked: Server? = null,
) {
    val isComplete get() = ServerForm.idFrom(name).isNotEmpty() && compose.isNotBlank()
    val draft get() = ComposeDraft(ServerForm.idFrom(name), name.trim(), compose, env)
    val canSave get() = checked != null && checked.issues.none { it.isSyntax }
}

private const val MAX_TEXT = 256 * 1024

/** The text of a file, or null if it is something else. */
private fun Context.readText(uri: Uri): String? = runCatching {
    contentResolver.openInputStream(uri)?.use { input ->
        val bytes = input.readNBytesCompat(MAX_TEXT + 1)
        if (bytes.size > MAX_TEXT) null else StandardCharsets.UTF_8.newDecoder().decode(ByteBuffer.wrap(bytes)).toString()
    }
}.getOrElse { if (it is CharacterCodingException || it is java.io.IOException || it is SecurityException) null else throw it }

/** InputStream.readNBytes needs Android 13. */
private fun java.io.InputStream.readNBytesCompat(max: Int): ByteArray {
    val out = java.io.ByteArrayOutputStream()
    val buffer = ByteArray(8192)
    while (out.size() < max) {
        val n = read(buffer, 0, minOf(buffer.size, max - out.size()))
        if (n < 0) break
        out.write(buffer, 0, n)
    }
    return out.toByteArray()
}

@Composable
fun ComposeFields(form: ComposeForm, showErrors: Boolean, wrongField: FocusRequester, context: Context, onForm: (ComposeForm) -> Unit, onUnreadable: () -> Unit) {
    val scope = rememberCoroutineScope()
    val latest by rememberUpdatedState(form) // the user can go on typing while a slow file arrives
    // Not on the main thread: the file can come from a cloud folder.
    fun read(uri: Uri, put: ComposeForm.(String) -> ComposeForm) = scope.launch {
        val text = withContext(Dispatchers.IO) { context.readText(uri) }
        if (text == null) onUnreadable() else onForm(latest.put(text))
    }
    val pickCompose = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        uri?.let { read(it) { text -> copy(compose = text, checked = null) } }
    }
    val pickEnv = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        uri?.let { read(it) { text -> copy(env = text, checked = null) } }
    }
    val noName = showErrors && ServerForm.idFrom(form.name).isEmpty()
    OutlinedTextField(
        form.name, { onForm(form.copy(name = it, checked = null)) }, Modifier.fillMaxWidth().focusIf(noName, wrongField),
        label = { Text(stringResource(R.string.field_name)) },
        supportingText = if (noName) ({ Text(stringResource(R.string.error_name)) }) else null,
        isError = noName,
        singleLine = true,
    )
    OutlineButton(stringResource(R.string.compose_pick), { pickCompose.launch(arrayOf("*/*")) }, Modifier.fillMaxWidth(), R.drawable.ic_file)
    val noText = showErrors && form.compose.isBlank()
    CodeField(
        form.compose, stringResource(R.string.compose_text), 8, Modifier.focusIf(noText && !noName, wrongField), isError = noText,
        language = Language.YAML,
    ) { onForm(form.copy(compose = it, checked = null)) }
    OutlineButton(stringResource(R.string.compose_pick_env), { pickEnv.launch(arrayOf("*/*")) }, Modifier.fillMaxWidth(), R.drawable.ic_file)
    CodeField(form.env, stringResource(R.string.compose_env), 3, language = Language.ENV) { onForm(form.copy(env = it, checked = null)) }
    Text(stringResource(R.string.compose_env_help), color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodySmall)
    form.checked?.let { Issues(it.issues, sayOk = true) }
}

@Composable
fun CodeField(
    text: String, label: String, lines: Int, modifier: Modifier = Modifier, enabled: Boolean = true, isError: Boolean = false,
    language: Language? = null, onChange: (String) -> Unit,
) = OutlinedTextField(
    text, onChange, modifier.fillMaxWidth(),
    visualTransformation = rememberHighlighting(language),
    enabled = enabled,
    isError = isError,
    label = { Text(label) },
    textStyle = MaterialTheme.typography.bodyMedium.copy(fontFamily = FontFamily.Monospace),
    keyboardOptions = KeyboardOptions(KeyboardCapitalization.None, autoCorrectEnabled = false),
    minLines = lines,
    maxLines = 18, // then it scrolls inside, so that the buttons stay near
)

/** Only the first wrong field has the requester that leads to it. */
fun Modifier.focusIf(first: Boolean, requester: FocusRequester) = if (first) focusRequester(requester) else this

/** What the check found. The level is in the words and the icon, not only in the colour. */
@Composable
fun Issues(issues: List<Issue>, sayOk: Boolean = false) {
    if (issues.isEmpty() && sayOk) {
        IconText(R.drawable.ic_check, stringResource(R.string.check_ok), color = MaterialTheme.colorScheme.secondary)
    }
    issues.forEach {
        when (it.level) {
            "blocked" -> Notice(stringResource(R.string.check_blocked, it.message), error = true)
            "adapted" -> IconText(R.drawable.ic_check, stringResource(R.string.check_adapted, it.message), color = MaterialTheme.colorScheme.onSurfaceVariant)
            else -> Notice(stringResource(R.string.check_warning, it.message))
        }
    }
}
