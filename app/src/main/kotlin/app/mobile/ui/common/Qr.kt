package app.mobile.ui.common

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import app.mobile.core.QrCode
import kotlin.math.ceil

/** Always dark on white, also in the dark theme: many cameras cannot read it the other way round. */
@Composable
fun QrImage(text: String, description: String, modifier: Modifier = Modifier) {
    val code = remember(text) { QrCode.of(text) }
    Canvas(
        modifier.widthIn(max = 320.dp).fillMaxWidth().aspectRatio(1f).clip(MaterialTheme.shapes.medium).background(Color.White)
            .padding(20.dp).semantics { contentDescription = description; role = Role.Image },
    ) {
        val step = size.width / code.size
        val square = Size(ceil(step), ceil(step)) // no thin lines between squares
        for (y in 0 until code.size) for (x in 0 until code.size) {
            if (code.isDark(x, y)) drawRect(Color.Black, Offset(x * step, y * step), square)
        }
    }
}
