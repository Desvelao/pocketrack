@file:OptIn(androidx.compose.ui.text.ExperimentalTextApi::class)

package app.mobile.ui.theme

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Shapes
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.Font
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontVariation
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import app.mobile.R
import app.mobile.core.ThemeMode

private val Blue = Color(0xFF2440E0)
private val Yellow = Color(0xFFFFD23F)
private val Navy = Color(0xFF141A4A)

/** The "Party" look. The header is blue in both themes; [ColorScheme.tertiary] is the yellow of main actions. */
object Party {
    val header = Blue
    val onHeader = Color.White
    val headerTrack = Color(0xFF7E90F5)
}

private val LightColors = lightColorScheme(
    primary = Blue, onPrimary = Color.White,
    primaryContainer = Color(0xFFD5DEFF), onPrimaryContainer = Navy,
    secondary = Color(0xFF0A6B4B), onSecondary = Color.White,
    secondaryContainer = Color(0xFFD5DEFF), onSecondaryContainer = Navy,
    tertiary = Yellow, onTertiary = Navy,
    background = Color.White, onBackground = Navy,
    surface = Color.White, onSurface = Navy,
    onSurfaceVariant = Color(0xFF4B5280),
    surfaceContainerLowest = Color.White, surfaceContainerLow = Color(0xFFF3F6FF),
    surfaceContainer = Color(0xFFEAF0FF), surfaceContainerHigh = Color(0xFFEAF0FF),
    surfaceContainerHighest = Color(0xFFDDE6FF),
    outline = Color(0xFF6B73A8), outlineVariant = Color(0xFFC3D0FF),
    error = Color(0xFFB3261E), onError = Color.White,
)

private val DarkColors = darkColorScheme(
    primary = Color(0xFFAEBCFF), onPrimary = Color(0xFF10143A),
    primaryContainer = Color(0xFF3A438C), onPrimaryContainer = Color(0xFFF3F5FF),
    secondary = Color(0xFF7BE3B8), onSecondary = Color(0xFF10143A),
    secondaryContainer = Color(0xFF3A438C), onSecondaryContainer = Color(0xFFF3F5FF),
    tertiary = Yellow, onTertiary = Navy,
    background = Color(0xFF10143A), onBackground = Color(0xFFF3F5FF),
    surface = Color(0xFF10143A), onSurface = Color(0xFFF3F5FF),
    onSurfaceVariant = Color(0xFFB9C0EC),
    surfaceContainerLowest = Color(0xFF0B0E2C), surfaceContainerLow = Color(0xFF171C48),
    surfaceContainer = Color(0xFF1D2355), surfaceContainerHigh = Color(0xFF252C66),
    surfaceContainerHighest = Color(0xFF2D3576),
    outline = Color(0xFF8D96D6), outlineVariant = Color(0xFF3A438C),
    error = Color(0xFFFFB4AB), onError = Color(0xFF690005),
)

/** The colours of the text in the editors, readable on the background of each theme. */
data class CodeColors(val comment: Color, val key: Color, val string: Color, val number: Color, val variable: Color, val keyword: Color)

val LightCode = CodeColors(
    comment = Color(0xFF636985), key = Blue, string = Color(0xFF0A6B4B), number = Color(0xFF8F4700),
    variable = Color(0xFF8A2A9E), keyword = Color(0xFFA3195B),
)

val DarkCode = CodeColors(
    comment = Color(0xFF9096BC), key = Color(0xFF9DB0FF), string = Color(0xFF7BE3B8), number = Color(0xFFFFD23F),
    variable = Color(0xFFF0A8FF), keyword = Color(0xFFFF9EC4),
)

private fun family(resource: Int, vararg weights: Int) = FontFamily(
    weights.map {
        Font(resource, FontWeight(it), variationSettings = FontVariation.Settings(FontVariation.weight(it)))
    },
)

private val Display = family(R.font.fredoka, 600)
private val Body = family(R.font.nunito, 400, 700)

private fun display(size: Int, line: Int) =
    TextStyle(fontFamily = Display, fontWeight = FontWeight.SemiBold, fontSize = size.sp, lineHeight = line.sp)

private fun body(size: Int, line: Int, weight: Int = 400) =
    TextStyle(fontFamily = Body, fontWeight = FontWeight(weight), fontSize = size.sp, lineHeight = line.sp)

private val AppTypography = Typography(
    headlineLarge = display(32, 36), headlineMedium = display(28, 32), headlineSmall = display(24, 29),
    titleLarge = display(20, 26), titleMedium = display(19, 24), titleSmall = display(16, 22),
    bodyLarge = body(16, 23), bodyMedium = body(15, 21), bodySmall = body(14, 19),
    labelLarge = body(15, 20, 700), labelMedium = body(14, 18, 700), labelSmall = body(13, 17, 700),
)

private val AppShapes = Shapes(
    small = RoundedCornerShape(12.dp), medium = RoundedCornerShape(16.dp), large = RoundedCornerShape(24.dp),
    extraLarge = RoundedCornerShape(28.dp),
)

@Composable
fun isDark(mode: ThemeMode) = mode == ThemeMode.DARK || mode == ThemeMode.SYSTEM && isSystemInDarkTheme()

/** App-wide Material 3 theme. */
@Composable
fun AppTheme(mode: ThemeMode = ThemeMode.SYSTEM, content: @Composable () -> Unit) {
    MaterialTheme(
        colorScheme = if (isDark(mode)) DarkColors else LightColors,
        typography = AppTypography,
        shapes = AppShapes,
        content = content,
    )
}
