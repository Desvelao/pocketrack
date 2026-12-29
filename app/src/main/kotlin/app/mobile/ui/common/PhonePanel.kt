package app.mobile.ui.common

import android.text.format.Formatter
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import app.mobile.R
import app.mobile.core.PhoneHealth
import app.mobile.core.PhoneHealth.Warning

val Warning.text: Int
    get() = when (this) {
        Warning.HOT -> R.string.phone_hot
        Warning.LOW_BATTERY -> R.string.phone_low_battery
        Warning.LOW_MEMORY -> R.string.phone_low_memory
    }

/** Battery, temperature and memory in one line, and what the user should do about them. */
@Composable
fun ColumnScope.PhoneStatus(health: PhoneHealth?) {
    if (health == null) return
    health.warnings.forEach { Notice(stringResource(it.text), error = true) }
    val parts = listOfNotNull(
        health.battery?.let { stringResource(if (health.charging) R.string.phone_charging else R.string.phone_battery, it) },
        health.temperature?.let { stringResource(R.string.phone_temperature, it) },
        health.freeMemory.takeIf { it > 0 }?.let { stringResource(R.string.phone_memory, Formatter.formatShortFileSize(LocalContext.current, it)) },
    )
    if (parts.isNotEmpty()) {
        Text(parts.joinToString(" · "), color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodySmall)
    }
}
