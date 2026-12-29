package app.mobile

import android.content.Intent
import android.graphics.Color
import android.net.Uri
import android.os.Bundle
import android.widget.Toast
import androidx.activity.SystemBarStyle
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.appcompat.app.AppCompatActivity
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.Surface
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.core.content.IntentCompat
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import app.mobile.agent.ImageImporter
import app.mobile.core.ThemeMode
import app.mobile.data.AppSettings
import app.mobile.ui.AppNavigation
import app.mobile.ui.theme.AppTheme
import app.mobile.ui.theme.isDark
import dagger.hilt.android.AndroidEntryPoint
import javax.inject.Inject

@AndroidEntryPoint
class MainActivity : AppCompatActivity() {
    @Inject lateinit var settings: AppSettings
    @Inject lateinit var importer: ImageImporter
    private var shared by mutableIntStateOf(0)

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        // After a rotation the same intent comes again.
        if (savedInstanceState == null) receive(intent)
        enableEdgeToEdge()
        setContent {
            val mode by settings.theme.collectAsStateWithLifecycle(ThemeMode.SYSTEM)
            // Null until it is known, so that the setup does not flash up on every start.
            val setupDone by settings.setupDone.collectAsStateWithLifecycle<Boolean?>(null)
            val dark = isDark(mode)
            LaunchedEffect(dark) {
                val clear = Color.TRANSPARENT
                enableEdgeToEdge(
                    // Every screen has the blue header behind the status bar.
                    SystemBarStyle.dark(clear),
                    if (dark) SystemBarStyle.dark(clear) else SystemBarStyle.light(clear, 0x80141A4A.toInt()),
                )
            }
            AppTheme(mode) {
                // The surface fills the whole window (including behind the system bars); only its content is inset.
                Surface(Modifier.fillMaxSize()) { setupDone?.let { AppNavigation(it, shared) } }
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        receive(intent)
    }

    /** An image file from Share or Open with. The agent only reads it: the user still has to confirm the import. */
    private fun receive(intent: Intent) {
        // Opened from Recents, the intent that started the task comes again. Its file was taken then.
        if (intent.flags and Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY != 0) return
        val uri = when (intent.action) {
            Intent.ACTION_VIEW -> intent.data
            Intent.ACTION_SEND -> IntentCompat.getParcelableExtra(intent, Intent.EXTRA_STREAM, Uri::class.java)
            else -> null
        }
        if (uri?.scheme != "content") return
        if (!importer.start(uri)) Toast.makeText(this, R.string.import_busy, Toast.LENGTH_LONG).show()
        shared++
    }
}
