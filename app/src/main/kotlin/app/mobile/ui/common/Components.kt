package app.mobile.ui.common

import androidx.annotation.DrawableRes
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.WindowInsetsSides
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.only
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.layout.windowInsetsTopHeight
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.FilledIconButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.mobile.R
import app.mobile.core.Server
import app.mobile.core.ServerState
import app.mobile.core.wrongScheme
import app.mobile.ui.theme.Party

/** A page: blue header, then content that scrolls with it. Keeps lines readable on wide screens. */
@Composable
fun PartyPage(
    title: String,
    subtitle: String? = null,
    onBack: (() -> Unit)? = null,
    headerContent: (@Composable ColumnScope.() -> Unit)? = null,
    content: @Composable ColumnScope.() -> Unit,
) {
    Column(Modifier.fillMaxSize().imePadding()) {
        // Stays in place, so that what scrolls never runs under the clock and icons of the status bar.
        Spacer(Modifier.fillMaxWidth().windowInsetsTopHeight(WindowInsets.safeDrawing).background(Party.header))
        Column(Modifier.fillMaxWidth().weight(1f).verticalScroll(rememberScrollState())) {
            Box(
                Modifier.fillMaxWidth()
                    .clip(RoundedCornerShape(bottomStart = 32.dp, bottomEnd = 32.dp))
                    .background(Party.header)
                    .windowInsetsPadding(WindowInsets.safeDrawing.only(WindowInsetsSides.Horizontal)),
                contentAlignment = Alignment.TopCenter,
            ) {
                Column(
                    Modifier.widthIn(max = 640.dp).fillMaxWidth().padding(20.dp, 20.dp, 20.dp, 26.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        if (onBack != null) {
                            FilledIconButton(
                                onBack,
                                Modifier.size(48.dp),
                                colors = IconButtonDefaults.filledIconButtonColors(Party.onHeader, Party.header),
                            ) { Icon(painterResource(R.drawable.ic_back), stringResource(R.string.action_back)) }
                        }
                        Text(
                            title,
                            Modifier.semantics { heading() },
                            color = Party.onHeader,
                            style = MaterialTheme.typography.headlineLarge,
                        )
                    }
                    if (subtitle != null) {
                        Text(
                            subtitle,
                            Modifier.semantics { liveRegion = LiveRegionMode.Polite },
                            color = Party.onHeader,
                            style = MaterialTheme.typography.labelLarge,
                        )
                    }
                    headerContent?.invoke(this)
                }
            }
            Box(
                Modifier.fillMaxWidth().windowInsetsPadding(WindowInsets.safeDrawing.only(WindowInsetsSides.Horizontal)),
                contentAlignment = Alignment.TopCenter,
            ) {
                Column(
                    Modifier.widthIn(max = 640.dp).fillMaxWidth().padding(20.dp, 22.dp),
                    verticalArrangement = Arrangement.spacedBy(14.dp),
                    content = content,
                )
            }
        }
    }
}

/** The one yellow button of a screen. */
@Composable
fun MainButton(text: String, onClick: () -> Unit, modifier: Modifier = Modifier, @DrawableRes icon: Int? = null, busy: Boolean = false) {
    val colors = MaterialTheme.colorScheme
    Button(
        onClick,
        modifier.fillMaxWidth().heightIn(min = 60.dp),
        enabled = !busy,
        shape = RoundedCornerShape(30.dp),
        colors = ButtonDefaults.buttonColors(
            colors.tertiary, colors.onTertiary, colors.tertiary.copy(alpha = .6f), colors.onTertiary,
        ),
    ) {
        if (busy) {
            CircularProgressIndicator(Modifier.size(22.dp), color = colors.onTertiary, strokeWidth = 3.dp)
            Spacer(Modifier.size(10.dp))
        } else if (icon != null) {
            Icon(painterResource(icon), null)
            Spacer(Modifier.size(10.dp))
        }
        Text(text, style = MaterialTheme.typography.titleLarge)
    }
}

@Composable
fun OutlineButton(
    text: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    @DrawableRes icon: Int? = null,
    color: Color = MaterialTheme.colorScheme.primary,
    enabled: Boolean = true,
) {
    OutlinedButton(
        onClick,
        modifier.heightIn(min = 52.dp),
        enabled = enabled,
        shape = RoundedCornerShape(26.dp),
        border = BorderStroke(2.dp, if (enabled) color else color.copy(alpha = .4f)),
        colors = ButtonDefaults.outlinedButtonColors(contentColor = color, disabledContentColor = color.copy(alpha = .6f)),
        contentPadding = PaddingValues(horizontal = 16.dp, vertical = 8.dp),
    ) {
        if (icon != null) {
            Icon(painterResource(icon), null, Modifier.size(20.dp))
            Spacer(Modifier.size(8.dp))
        }
        Text(text, style = MaterialTheme.typography.labelLarge)
    }
}

@Composable
fun PartyCard(modifier: Modifier = Modifier, content: @Composable ColumnScope.() -> Unit) {
    Surface(modifier.fillMaxWidth(), MaterialTheme.shapes.large, MaterialTheme.colorScheme.surfaceContainer) {
        Column(Modifier.padding(20.dp), Arrangement.spacedBy(12.dp), content = content)
    }
}

@Composable
fun SectionTitle(text: String, modifier: Modifier = Modifier) =
    Text(text, modifier.semantics { heading() }, style = MaterialTheme.typography.titleLarge)

/** An icon and words, never only a colour. */
@Composable
fun Notice(text: String, modifier: Modifier = Modifier, error: Boolean = false) {
    val color = if (error) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurfaceVariant
    IconText(R.drawable.ic_warn, text.replaceFirstChar { it.uppercase() }, modifier.semantics { liveRegion = LiveRegionMode.Polite }, color)
}

@Composable
fun Good(text: String) = IconText(
    R.drawable.ic_check, text, Modifier.semantics { liveRegion = LiveRegionMode.Polite }, MaterialTheme.colorScheme.secondary,
)

@Composable
fun IconText(@DrawableRes icon: Int, text: String, modifier: Modifier = Modifier, color: Color, trailing: @Composable RowScope.() -> Unit = {}) {
    Row(modifier, Arrangement.spacedBy(8.dp), Alignment.CenterVertically) {
        Icon(painterResource(icon), null, Modifier.size(20.dp), tint = color)
        Text(text, Modifier.weight(1f, fill = false), color = color, style = MaterialTheme.typography.labelMedium, overflow = TextOverflow.Ellipsis)
        trailing()
    }
}

/** Says that the link of the app is not the one from the settings, and why. */
@Composable
fun ProtocolNotice(server: Server) {
    server.wrongScheme?.let { Notice(stringResource(R.string.wrong_protocol, it, server.scheme), error = true) }
}

@Composable
fun StateLine(state: ServerState) {
    val colors = MaterialTheme.colorScheme
    val (icon, color) = when (state) {
        ServerState.RUNNING, ServerState.DONE -> R.drawable.ic_check to colors.secondary
        ServerState.WAITING, ServerState.STARTING, ServerState.INSTALLING, ServerState.STOPPING -> R.drawable.ic_restart to colors.onSurfaceVariant
        ServerState.UNHEALTHY, ServerState.RESTARTING, ServerState.FAILED -> R.drawable.ic_warn to colors.error
        ServerState.STOPPED, ServerState.UNKNOWN -> R.drawable.ic_off to colors.onSurfaceVariant
    }
    IconText(icon, stringResource(state.label), color = color)
}

val ServerState.label: Int
    get() = when (this) {
        ServerState.STOPPED -> R.string.state_stopped
        ServerState.WAITING -> R.string.state_waiting
        ServerState.DONE -> R.string.state_done
        ServerState.INSTALLING -> R.string.state_installing
        ServerState.STARTING -> R.string.state_starting
        ServerState.RUNNING -> R.string.state_running
        ServerState.UNHEALTHY -> R.string.state_unhealthy
        ServerState.RESTARTING -> R.string.state_restarting
        ServerState.STOPPING -> R.string.state_stopping
        ServerState.FAILED -> R.string.state_failed
        ServerState.UNKNOWN -> R.string.state_unknown
    }
