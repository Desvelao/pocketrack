package app.mobile.ui.common

import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.input.OffsetMapping
import androidx.compose.ui.text.input.TransformedText
import androidx.compose.ui.text.input.VisualTransformation
import app.mobile.core.Language
import app.mobile.core.TokenKind
import app.mobile.core.highlight
import app.mobile.ui.theme.DarkCode
import app.mobile.ui.theme.LightCode

/** Colours a text field by [language]. The text itself stays as it is, and so do the cursor and the selection. */
@Composable
fun rememberHighlighting(language: Language?): VisualTransformation {
    val colors = if (MaterialTheme.colorScheme.surface.luminance() < 0.5f) DarkCode else LightCode
    return remember(language, colors) {
        if (language == null) return@remember VisualTransformation.None
        VisualTransformation { text ->
            val styles = highlight(text.text, language).map {
                val color = when (it.kind) {
                    TokenKind.COMMENT -> colors.comment
                    TokenKind.KEY -> colors.key
                    TokenKind.STRING -> colors.string
                    TokenKind.NUMBER -> colors.number
                    TokenKind.VARIABLE -> colors.variable
                    TokenKind.KEYWORD -> colors.keyword
                }
                AnnotatedString.Range(SpanStyle(color = color), it.start, it.end)
            }
            TransformedText(AnnotatedString(text.text, text.spanStyles + styles), OffsetMapping.Identity)
        }
    }
}
