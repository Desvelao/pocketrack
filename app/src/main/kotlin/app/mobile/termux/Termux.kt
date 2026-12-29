package app.mobile.termux

import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.os.PowerManager
import androidx.core.content.ContextCompat
import dagger.hilt.android.qualifiers.ApplicationContext
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicInteger
import javax.inject.Inject
import javax.inject.Singleton
import kotlin.time.Duration
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.withTimeoutOrNull

/** What a finished command left behind. */
data class TermuxResult(val exitCode: Int, val output: String, val error: String) {
    val ok get() = exitCode == 0
}

/** What the setup needs of [Termux]. */
interface TermuxApi {
    val isInstalled: Boolean
    val isPermitted: Boolean
    val isBatteryUnrestricted: Boolean
    suspend fun run(script: String, timeout: Duration): TermuxResult?
}

/** Sends commands to the Termux app: https://github.com/termux/termux-app/wiki/RUN_COMMAND-Intent */
@Singleton
class Termux @Inject constructor(@ApplicationContext private val context: Context) : TermuxApi {
    override val isInstalled: Boolean
        get() = runCatching { context.packageManager.getPackageInfo(PACKAGE, 0) }.isSuccess

    override val isPermitted: Boolean
        get() = ContextCompat.checkSelfPermission(context, PERMISSION) == PackageManager.PERMISSION_GRANTED

    override val isBatteryUnrestricted: Boolean
        get() = context.getSystemService(PowerManager::class.java).isIgnoringBatteryOptimizations(PACKAGE)

    fun openIntent(): Intent? = context.packageManager.getLaunchIntentForPackage(PACKAGE)

    /** Runs a script and waits for its result; null if Termux refused it or stayed silent. */
    override suspend fun run(script: String, timeout: Duration): TermuxResult? {
        val command = start(script) ?: return null
        return try {
            withTimeoutOrNull(timeout) { command.result.await() }
        } finally {
            command.close()
        }
    }

    /**
     * Starts a script that may go on for long, null if Termux refused it. The app must be in the foreground. Close the
     * command once its result does not matter anymore; the script goes on.
     */
    fun start(script: String): Command? {
        val id = nextId.incrementAndGet()
        val waiting = CompletableDeferred<TermuxResult>()
        results[id] = waiting
        if (send(script, id)) return Command(id, waiting)
        results.remove(id)
        return null
    }

    class Command internal constructor(private val id: Int, val result: Deferred<TermuxResult>) : AutoCloseable {
        override fun close() {
            results.remove(id)
        }
    }

    private fun send(script: String, id: Int): Boolean {
        val intent = Intent("com.termux.RUN_COMMAND").setClassName(PACKAGE, "com.termux.app.RunCommandService")
            .putExtra("com.termux.RUN_COMMAND_PATH", "/data/data/com.termux/files/usr/bin/bash")
            .putExtra("com.termux.RUN_COMMAND_STDIN", script)
            .putExtra("com.termux.RUN_COMMAND_BACKGROUND", true)
        val reply = Intent(context, TermuxResultReceiver::class.java).putExtra(EXTRA_ID, id)
        // Termux adds the result to the intent, so it has to be mutable. It names its receiver, so it is safe.
        val mutable = if (Build.VERSION.SDK_INT >= 31) PendingIntent.FLAG_MUTABLE else 0
        val pending = PendingIntent.getBroadcast(context, id, reply, PendingIntent.FLAG_ONE_SHOT or mutable)
        intent.putExtra("com.termux.RUN_COMMAND_PENDING_INTENT", pending)
        // Without the permission, or from the background, Android refuses with different exceptions.
        return runCatching { ContextCompat.startForegroundService(context, intent) }.isSuccess
    }

    companion object {
        const val PACKAGE = "com.termux"
        const val PERMISSION = "com.termux.permission.RUN_COMMAND"
        internal const val EXTRA_ID = "id"
        private val nextId = AtomicInteger(System.identityHashCode(this) and 0xffff)
        internal val results = ConcurrentHashMap<Int, CompletableDeferred<TermuxResult>>()
    }
}

class TermuxResultReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val bundle = intent.getBundleExtra("result") ?: return
        val result = TermuxResult(
            exitCode = bundle.getInt("exitCode", -1),
            output = bundle.getString("stdout").orEmpty(),
            error = listOf(bundle.getString("stderr"), bundle.getString("errmsg"))
                .filterNot { it.isNullOrBlank() }.joinToString("\n"),
        )
        Termux.results[intent.getIntExtra(Termux.EXTRA_ID, 0)]?.complete(result)
    }
}
