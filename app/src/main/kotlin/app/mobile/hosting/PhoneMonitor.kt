package app.mobile.hosting

import android.app.ActivityManager
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.os.BatteryManager
import app.mobile.core.PhoneHealth
import dagger.hilt.android.qualifiers.ApplicationContext
import javax.inject.Inject
import javax.inject.Singleton
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.flow

/** Looks at the battery and the memory of the phone while somebody collects [health]. */
@Singleton
class PhoneMonitor @Inject constructor(@ApplicationContext private val context: Context) {
    val health = flow { while (true) { emit(read()); delay(10_000) } }.distinctUntilChanged()

    private fun read(): PhoneHealth {
        // Without a receiver this only returns the last known state.
        val battery = context.registerReceiver(null, IntentFilter(Intent.ACTION_BATTERY_CHANGED))
        fun value(name: String) = battery?.getIntExtra(name, -1)?.takeIf { it >= 0 }
        val level = value(BatteryManager.EXTRA_LEVEL)
        val scale = value(BatteryManager.EXTRA_SCALE)
        val memory = ActivityManager.MemoryInfo().also { context.getSystemService(ActivityManager::class.java).getMemoryInfo(it) }
        return PhoneHealth(
            battery = if (level != null && scale != null && scale > 0) level * 100 / scale else null,
            charging = (value(BatteryManager.EXTRA_PLUGGED) ?: 0) != 0,
            temperature = value(BatteryManager.EXTRA_TEMPERATURE)?.let { it / 10.0 }?.takeIf { it > 0 }, // tenths; 0 means unknown
            freeMemory = memory.availMem / STEP * STEP,
            lowMemory = memory.lowMemory,
        )
    }

    private companion object {
        const val STEP = 50_000_000L // so that tiny changes do not redraw anything
    }
}
