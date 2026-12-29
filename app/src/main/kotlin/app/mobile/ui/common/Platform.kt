package app.mobile.ui.common

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.os.Build
import android.widget.Toast
import androidx.annotation.StringRes
import androidx.core.net.toUri
import app.mobile.R

/** Opens a link; says so if there is no browser. */
fun Context.openLink(url: String) = open(Intent(Intent.ACTION_VIEW, url.toUri()), R.string.about_no_browser)

/** Opens a page of Android or of another app; says [failure] if the phone does not have it. */
fun Context.open(intent: Intent, @StringRes failure: Int = R.string.open_failed) {
    if (runCatching { startActivity(intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }.isFailure) {
        Toast.makeText(this, failure, Toast.LENGTH_SHORT).show()
    }
}

fun Context.copy(text: String) {
    getSystemService(ClipboardManager::class.java).setPrimaryClip(ClipData.newPlainText(getString(R.string.app_name), text))
    // Newer versions of Android show it by themselves.
    if (Build.VERSION.SDK_INT < 33) Toast.makeText(this, R.string.setup_copied, Toast.LENGTH_SHORT).show()
}
