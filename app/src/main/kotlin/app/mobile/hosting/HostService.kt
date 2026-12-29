package app.mobile.hosting

import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.IBinder
import androidx.core.app.NotificationCompat
import androidx.core.app.ServiceCompat
import app.mobile.MainActivity
import app.mobile.R
import app.mobile.core.HostAlert
import app.mobile.core.hostAlert
import app.mobile.core.linkAt
import app.mobile.ui.common.text
import dagger.hilt.android.AndroidEntryPoint
import javax.inject.Inject
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.launch

/** Shows that somebody hosts, and so keeps the app and its hotspot alive while the screen is off. */
@AndroidEntryPoint
class HostService : Service() {
    @Inject lateinit var controller: HostController
    @Inject lateinit var monitor: PhoneMonitor
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main)

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        val manager = getSystemService(NotificationManager::class.java)
        manager.createNotificationChannel(
            NotificationChannel(CHANNEL, getString(R.string.host_channel), NotificationManager.IMPORTANCE_LOW),
        )
        manager.createNotificationChannel(
            NotificationChannel(ALERTS, getString(R.string.host_alert_channel), NotificationManager.IMPORTANCE_HIGH),
        )
        ServiceCompat.startForeground(this, ID, notification(null, null), ServiceInfo.FOREGROUND_SERVICE_TYPE_CONNECTED_DEVICE)
        watch(manager)
        scope.launch {
            combine(controller.state, monitor.health) { host, phone ->
                val link = host.address?.let { host.server?.linkAt(it) }
                val warning = phone.warnings.firstOrNull()?.let { getString(it.text) }
                // The problem comes first: a collapsed notification only shows one line.
                val problem = hostAlert(host.problem, host.server?.state, host.refused != null)?.let { words(it, host.refused) }
                host.server?.name to listOfNotNull(problem, warning, link).joinToString("\n")
            }.distinctUntilChanged().collect { (name, text) -> manager.notify(ID, notification(name, text)) }
        }
    }

    /** A second notification, which makes a sound: the one of the service is quiet. */
    private fun watch(manager: NotificationManager) = scope.launch {
        combine(controller.state, monitor.health) { host, _ ->
            val alert = hostAlert(host.problem, host.server?.state, host.refused != null)
            Triple(alert, alert?.let { words(it, host.refused) }, host.server?.name)
        }.distinctUntilChanged().collectLatest { (alert, text, name) ->
            if (alert == null || text == null) return@collectLatest manager.cancel(ALERT_ID)
            if (alert.mayPass) delay(10_000) // collectLatest ends the wait if it is over before
            manager.notify(ALERT_ID, alertNotification(text, name))
        }
    }

    private fun words(alert: HostAlert, refused: String?) =
        if (alert == HostAlert.REFUSED) getString(R.string.host_agent_refused, refused) else getString(alert.text)

    private fun alertNotification(text: String, name: String?) = NotificationCompat.Builder(this, ALERTS)
        .setSmallIcon(R.drawable.ic_warn)
        .setContentTitle(if (name == null) getString(R.string.host_channel) else getString(R.string.host_notification, name))
        .setContentText(text)
        .setStyle(NotificationCompat.BigTextStyle().bigText(text))
        .setCategory(NotificationCompat.CATEGORY_ERROR)
        .setContentIntent(open())
        .setAutoCancel(true)
        .build()

    private fun open() = PendingIntent.getActivity(
        this, 0, Intent(this, MainActivity::class.java).setFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP), PendingIntent.FLAG_IMMUTABLE,
    )

    private val HostAlert.text: Int
        get() = when (this) {
            HostAlert.HOTSPOT_REFUSED -> R.string.host_refused
            HostAlert.HOTSPOT_STOPPED -> R.string.host_stopped
            HostAlert.AGENT -> R.string.error_agent
            HostAlert.REFUSED -> R.string.host_agent_refused
            HostAlert.FAILED -> R.string.state_failed
            HostAlert.UNHEALTHY -> R.string.state_unhealthy
        }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        // After a restart of the app nobody hosts any more, so there is nothing to keep alive.
        if (intent?.action == STOP || controller.state.value.serverId == null) {
            controller.stop()
            stopSelf()
        }
        return START_NOT_STICKY
    }

    override fun onDestroy() {
        scope.cancel()
        getSystemService(NotificationManager::class.java).cancel(ALERT_ID) // hosting is over
        super.onDestroy()
    }

    private fun notification(name: String?, text: String?) = NotificationCompat.Builder(this, CHANNEL)
        .setSmallIcon(R.drawable.ic_wifi)
        .setContentTitle(if (name == null) getString(R.string.host_notification_starting) else getString(R.string.host_notification, name))
        .setContentText(text)
        .setStyle(NotificationCompat.BigTextStyle().bigText(text))
        .setOngoing(true)
        .setContentIntent(open())
        .addAction(
            R.drawable.ic_stop, getString(R.string.host_stop),
            PendingIntent.getService(this, 1, Intent(this, HostService::class.java).setAction(STOP), PendingIntent.FLAG_IMMUTABLE),
        )
        .build()

    private companion object {
        const val CHANNEL = "hosting"
        const val ID = 1
        const val ALERTS = "hosting_problem"
        const val ALERT_ID = 2
        const val STOP = "stop"
    }
}
