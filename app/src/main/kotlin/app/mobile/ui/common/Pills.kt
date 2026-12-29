package app.mobile.ui.common

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp

/** Two or three short options, as docs/APP_STANDARDS.md describes them. More go in rows of two, so that words fit. */
@Composable
fun <T> Pills(options: List<Pair<T, String>>, selected: T, onSelect: (T) -> Unit) {
    val colors = MaterialTheme.colorScheme
    Column(Modifier.fillMaxWidth().selectableGroup(), Arrangement.spacedBy(8.dp)) {
        options.chunked(if (options.size > 3) 2 else 3).forEach { row ->
            Row(Modifier.fillMaxWidth(), Arrangement.spacedBy(8.dp)) {
                row.forEach { (value, label) ->
                    val on = value == selected
                    Surface(
                        Modifier.weight(1f).clip(MaterialTheme.shapes.medium).selectable(on, role = Role.RadioButton) { onSelect(value) },
                        MaterialTheme.shapes.medium,
                        if (on) colors.secondaryContainer else Color.Transparent,
                        border = BorderStroke(if (on) 2.dp else 1.dp, if (on) colors.primary else colors.outlineVariant),
                    ) {
                        Box(Modifier.heightIn(min = 52.dp).padding(8.dp), Alignment.Center) {
                            Text(
                                label,
                                color = if (on) colors.primary else colors.onSurface,
                                style = MaterialTheme.typography.labelLarge,
                                textAlign = TextAlign.Center,
                            )
                        }
                    }
                }
            }
        }
    }
}
