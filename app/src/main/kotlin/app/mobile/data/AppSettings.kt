package app.mobile.data

import android.content.Context
import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.booleanPreferencesKey
import androidx.datastore.preferences.core.edit
import androidx.datastore.preferences.core.intPreferencesKey
import androidx.datastore.preferences.core.stringPreferencesKey
import androidx.datastore.preferences.core.stringSetPreferencesKey
import androidx.datastore.preferences.preferencesDataStore
import app.mobile.core.HostMode
import app.mobile.core.HotspotBand
import app.mobile.core.HotspotWish
import app.mobile.core.ThemeMode
import app.mobile.core.WifiNetwork
import dagger.hilt.android.qualifiers.ApplicationContext
import java.security.SecureRandom
import javax.inject.Inject
import javax.inject.Singleton
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.map

private val Context.store: DataStore<Preferences> by preferencesDataStore("settings")

/** What the setup remembers. */
interface SetupSettings {
    val childProcessesConfirmed: Flow<Boolean>
    val batterySkipped: Flow<Boolean>
    suspend fun setSetupDone()
    suspend fun setOff(off: Boolean)
    suspend fun setChildProcessesConfirmed()
    suspend fun setBatterySkipped()
}

/** What turning off and the wake lock remember. */
interface PowerSettings {
    /** The user turned everything off: nothing starts Termux by itself. */
    val off: Flow<Boolean>
    /** The servers that were on when it was turned off. */
    val resume: Flow<Set<String>>
    /** The optional setting that keeps [letSleep] in mind when the agent starts. */
    val rememberWakeLock: Flow<Boolean>
    /** The last button of the wake lock that worked was "Let sleep". */
    val letSleep: Flow<Boolean>
    /** The user stopped the agent and left the servers running: nothing starts it by itself. */
    val agentStopped: Flow<Boolean>
    suspend fun setOff(off: Boolean)
    suspend fun setAgentStopped(stopped: Boolean)
    suspend fun setResume(ids: Set<String>)
    suspend fun setLetSleep(letSleep: Boolean)
}

/** Whether the phone is to be kept awake while the agent runs. */
suspend fun PowerSettings.wakeLockWanted() = !(rememberWakeLock.first() && letSleep.first())

/** Small values that the app remembers. Backups are off, so the token never leaves the phone. */
@Singleton
class AppSettings @Inject constructor(@ApplicationContext private val context: Context) : SetupSettings, PowerSettings {
    val theme: Flow<ThemeMode> = context.store.data.map { p ->
        ThemeMode.entries.find { it.name == p[THEME] } ?: ThemeMode.SYSTEM
    }
    val setupDone: Flow<Boolean> = context.store.data.map { it[SETUP_DONE] ?: false }
    override val childProcessesConfirmed: Flow<Boolean> = context.store.data.map { it[CHILD_PROCESSES] ?: false }
    override val batterySkipped: Flow<Boolean> = context.store.data.map { it[BATTERY_SKIPPED] ?: false }

    override val off: Flow<Boolean> = context.store.data.map { it[OFF] ?: false }
    override val resume: Flow<Set<String>> = context.store.data.map { it[RESUME].orEmpty() }
    override val rememberWakeLock: Flow<Boolean> = context.store.data.map { it[REMEMBER_WAKE] ?: false }
    override val letSleep: Flow<Boolean> = context.store.data.map { it[LET_SLEEP] ?: false }
    override val agentStopped: Flow<Boolean> = context.store.data.map { it[AGENT_STOPPED] ?: false }
    override suspend fun setOff(off: Boolean) = set(OFF, off)
    override suspend fun setAgentStopped(stopped: Boolean) = set(AGENT_STOPPED, stopped)
    override suspend fun setResume(ids: Set<String>) = set(RESUME, ids)
    override suspend fun setLetSleep(letSleep: Boolean) = set(LET_SLEEP, letSleep)
    suspend fun setRememberWakeLock(remember: Boolean) = set(REMEMBER_WAKE, remember)

    /** The checksum and folder of the agent that was installed last, to notice when the app brings another one. */
    val installedAgent: Flow<String?> = context.store.data.map { it[AGENT] }

    /** The certificate of the agent, as Termux reported it, or null before the first installation. */
    suspend fun agentCertificate(): String? = context.store.data.first()[AGENT_CERTIFICATE]

    suspend fun setAgentCertificate(pem: String) = set(AGENT_CERTIFICATE, pem)

    /** How the user hosted last. */
    val hostMode: Flow<HostMode> = context.store.data.map { p -> HostMode.entries.find { it.name == p[HOST_MODE] } ?: HostMode.SYSTEM }

    /** The hotspot of the phone, as the user typed it: Android does not let apps read it. */
    val systemHotspot: Flow<WifiNetwork> = context.store.data.map {
        WifiNetwork(it[WIFI_NAME].orEmpty(), it[WIFI_PASSWORD].orEmpty(), it[WIFI_HIDDEN] ?: false)
    }

    /** What the user wants for the hotspot of this app, where Android lets it choose. */
    val appHotspot: Flow<HotspotWish> = context.store.data.map {
        HotspotWish(it[APP_WIFI_NAME].orEmpty(), it[APP_WIFI_PASSWORD].orEmpty(), HotspotBand.entries.getOrElse(it[APP_WIFI_BAND] ?: 0) { HotspotBand.AUTO })
    }

    suspend fun setHostMode(mode: HostMode) = set(HOST_MODE, mode.name)
    suspend fun setSystemHotspot(wifi: WifiNetwork) {
        context.store.edit { it[WIFI_NAME] = wifi.name; it[WIFI_PASSWORD] = wifi.password; it[WIFI_HIDDEN] = wifi.hidden }
    }
    suspend fun setAppHotspot(wish: HotspotWish) {
        context.store.edit { it[APP_WIFI_NAME] = wish.name; it[APP_WIFI_PASSWORD] = wish.password; it[APP_WIFI_BAND] = wish.band.ordinal }
    }

    suspend fun setTheme(mode: ThemeMode) = set(THEME, mode.name)
    override suspend fun setSetupDone() = set(SETUP_DONE, true)
    override suspend fun setChildProcessesConfirmed() = set(CHILD_PROCESSES, true)
    override suspend fun setBatterySkipped() = set(BATTERY_SKIPPED, true)
    suspend fun setInstalledAgent(installed: String) = set(AGENT, installed)

    /** The secret that the app and the agent share, or null before the first installation. */
    suspend fun token(): String? = context.store.data.first()[TOKEN]

    /**
     * The token, made now if there is none. One from before the agent had a certificate is replaced: it was sent to
     * whatever answered on the port.
     */
    suspend fun tokenOrNew(): String {
        val new = ByteArray(32).also { SecureRandom().nextBytes(it) }.joinToString("") { "%02x".format(it) }
        return context.store.edit { if (it[TOKEN] == null || it[AGENT_CERTIFICATE] == null) it[TOKEN] = new }[TOKEN]!!
    }

    private suspend fun <T> set(key: Preferences.Key<T>, value: T) {
        context.store.edit { it[key] = value }
    }

    private companion object {
        val THEME = stringPreferencesKey("theme")
        val SETUP_DONE = booleanPreferencesKey("setup_done")
        val CHILD_PROCESSES = booleanPreferencesKey("child_processes")
        val BATTERY_SKIPPED = booleanPreferencesKey("battery_skipped")
        val AGENT = stringPreferencesKey("agent_sha256")
        val HOST_MODE = stringPreferencesKey("host_mode")
        val WIFI_NAME = stringPreferencesKey("wifi_name")
        val WIFI_PASSWORD = stringPreferencesKey("wifi_password")
        val WIFI_HIDDEN = booleanPreferencesKey("wifi_hidden")
        val APP_WIFI_NAME = stringPreferencesKey("app_wifi_name")
        val APP_WIFI_PASSWORD = stringPreferencesKey("app_wifi_password")
        val APP_WIFI_BAND = intPreferencesKey("app_wifi_band")
        val TOKEN = stringPreferencesKey("agent_token")
        val AGENT_CERTIFICATE = stringPreferencesKey("agent_certificate")
        val OFF = booleanPreferencesKey("off")
        val AGENT_STOPPED = booleanPreferencesKey("agent_stopped")
        val RESUME = stringSetPreferencesKey("resume")
        val REMEMBER_WAKE = booleanPreferencesKey("remember_wake_lock")
        val LET_SLEEP = booleanPreferencesKey("let_sleep")
    }
}
