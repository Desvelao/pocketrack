package app.mobile.ui.images

import android.text.format.Formatter
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import app.mobile.R
import app.mobile.core.DownloadRequest
import app.mobile.core.PushCode
import app.mobile.core.RestoreDecision
import app.mobile.core.RestoreOffer
import app.mobile.core.Server
import app.mobile.core.ServerForm
import app.mobile.core.TestServer
import app.mobile.core.dayOf
import app.mobile.ui.common.MainButton
import app.mobile.ui.common.Notice
import app.mobile.ui.common.OutlineButton
import app.mobile.ui.common.PartyCard
import app.mobile.ui.common.SectionTitle
import java.time.ZoneId

@Composable
fun SecretField(value: String, label: String, help: String? = null, error: Boolean = false, onChange: (String) -> Unit) = OutlinedTextField(
    value, onChange, Modifier.fillMaxWidth(),
    label = { Text(label) },
    supportingText = help?.let { { Text(it) } },
    isError = error,
    singleLine = true,
    visualTransformation = PasswordVisualTransformation(),
    keyboardOptions = KeyboardOptions(autoCorrectEnabled = false, keyboardType = KeyboardType.Password),
)

/** Asks for the password of a backup. */
@Composable
fun PasswordCard(file: String, wrong: Boolean, onUnlock: (String) -> Unit, onCancel: () -> Unit) = PartyCard {
    var password by remember { mutableStateOf("") } // never saved
    SectionTitle(stringResource(R.string.restore_locked))
    if (file.isNotEmpty()) Text(file, style = MaterialTheme.typography.bodyLarge)
    SecretField(
        password, stringResource(R.string.restore_password), if (wrong) stringResource(R.string.restore_wrong_password) else null, wrong,
    ) { password = it }
    if (password.isNotEmpty()) MainButton(stringResource(R.string.restore_open), { onUnlock(password) })
    OutlineButton(stringResource(R.string.action_cancel), onCancel, Modifier.fillMaxWidth())
}

/** What a backup or a bundle would make. */
@Composable
fun OfferCard(
    offer: RestoreOffer, busy: Boolean,
    /** The private values that were typed, by [offer] and name. The caller keeps them, never in the saved state. */
    values: MutableMap<String, String>, onConfirm: (RestoreDecision) -> Unit, onCancel: () -> Unit) = PartyCard {
    var name by rememberSaveable(offer.token) { mutableStateOf(offer.name) }
    var replace by rememberSaveable(offer.token) { mutableStateOf(false) }
    SectionTitle(stringResource(if (offer.isBundle) R.string.restore_bundle else R.string.restore_backup, offer.name))
    Text(
        stringResource(R.string.restore_details, dayOf(offer.created, ZoneId.systemDefault(), LocalConfiguration.current.locales[0]), Formatter.formatShortFileSize(LocalContext.current, offer.size)),
        style = MaterialTheme.typography.bodySmall,
    )
    if (offer.exists) {
        Row(
            Modifier.fillMaxWidth().heightIn(min = 48.dp).toggleable(replace, role = Role.Switch) { replace = it },
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(stringResource(R.string.restore_replace), Modifier.weight(1f), style = MaterialTheme.typography.bodyLarge)
            Switch(replace, onCheckedChange = null)
        }
        if (replace) Notice(stringResource(R.string.restore_replace_text), error = true)
    }
    val id = if (replace) offer.id else if (name.trim() == offer.name && !offer.exists && offer.id != TestServer.ID) offer.id else ServerForm.idFrom(name)
    val taken = !replace && offer.exists && id == offer.id
    if (!replace) {
        OutlinedTextField(
            name, { name = it }, Modifier.fillMaxWidth(),
            label = { Text(stringResource(R.string.field_name)) },
            supportingText = if (id.isEmpty() || taken) ({ Text(stringResource(if (taken) R.string.restore_taken else R.string.error_name)) }) else null,
            isError = id.isEmpty() || taken,
            singleLine = true,
        )
    }
    if (offer.ask.isNotEmpty()) Text(stringResource(R.string.restore_ask), style = MaterialTheme.typography.bodyLarge)
    offer.ask.forEach { key -> SecretField(values["${offer.token}/$key"].orEmpty(), key) { values["${offer.token}/$key"] = it } }
    Notice(stringResource(R.string.restore_untrusted))
    if (id.isNotEmpty() && !taken) {
        MainButton(
            stringResource(if (replace) R.string.restore_replace_action else R.string.restore_action),
            { onConfirm(RestoreDecision(id, if (replace) offer.name else name.trim(), replace, offer.ask.associateWith { values["${offer.token}/$it"].orEmpty() }.filterValues { it.isNotEmpty() })) }, busy = busy,
        )
    }
    OutlineButton(stringResource(R.string.action_cancel), onCancel, Modifier.fillMaxWidth(), enabled = !busy)
}

/** A server that still runs the build from before the import. */
@Composable
fun OutdatedCard(server: Server, onOpen: () -> Unit, onRestart: () -> Unit) = PartyCard {
    SectionTitle(stringResource(R.string.outdated_title, server.name))
    Text(stringResource(R.string.outdated_text), style = MaterialTheme.typography.bodyLarge)
    MainButton(stringResource(R.string.outdated_restart), onRestart, icon = R.drawable.ic_restart)
    OutlineButton(stringResource(R.string.outdated_backup), onOpen, Modifier.fillMaxWidth())
}

@Composable
fun DownloadCard(
    registries: List<String>, form: DownloadForm, onForm: (DownloadForm?) -> Unit, onDownload: (DownloadRequest) -> Unit,
    onForget: (String) -> Unit,
) = PartyCard {
    SectionTitle(stringResource(R.string.download_title))
    Text(stringResource(R.string.download_text), style = MaterialTheme.typography.bodyLarge)
    val plain = KeyboardOptions(autoCorrectEnabled = false, keyboardType = KeyboardType.Uri)
    OutlinedTextField(
        form.name, { onForm(form.copy(name = it)) }, Modifier.fillMaxWidth(), label = { Text(stringResource(R.string.images_name)) },
        supportingText = { Text(stringResource(R.string.download_name_help)) }, singleLine = true, keyboardOptions = plain,
    )
    OutlinedTextField(
        form.user, { onForm(form.copy(user = it)) }, Modifier.fillMaxWidth(), label = { Text(stringResource(R.string.download_user)) },
        singleLine = true, keyboardOptions = plain,
    )
    SecretField(form.token, stringResource(R.string.download_token), stringResource(R.string.download_token_help)) { onForm(form.copy(token = it)) }
    registries.forEach { host ->
        OutlineButton(stringResource(R.string.download_forget, host), { onForget(host) }, Modifier.fillMaxWidth())
    }
    if (form.name.isNotBlank()) {
        MainButton(stringResource(R.string.download_action), { onDownload(DownloadRequest(form.name.trim(), form.user.trim(), form.token)) })
    }
    OutlineButton(stringResource(R.string.action_cancel), { onForm(null) }, Modifier.fillMaxWidth())
}

@Composable
fun PushCard(code: PushCode, onEnd: () -> Unit) = PartyCard {
    SectionTitle(stringResource(R.string.push_title))
    Text(stringResource(R.string.push_text), style = MaterialTheme.typography.bodyLarge)
    SelectionContainer {
        Text("make push-image FILE=image.tar.gz CODE=${code.code}", style = MaterialTheme.typography.bodyMedium.copy(fontFamily = FontFamily.Monospace))
    }
    Text(stringResource(R.string.push_life), style = MaterialTheme.typography.bodySmall)
    OutlineButton(stringResource(R.string.push_end), onEnd, Modifier.fillMaxWidth())
}
