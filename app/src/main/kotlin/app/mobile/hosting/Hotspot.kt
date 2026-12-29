package app.mobile.hosting

import android.Manifest
import android.annotation.SuppressLint
import android.content.Context
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.net.wifi.SoftApConfiguration
import android.net.wifi.WifiManager
import android.net.wifi.WifiManager.LocalOnlyHotspotCallback
import android.net.wifi.WifiManager.LocalOnlyHotspotReservation
import android.net.wifi.WifiSsid
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.util.SparseIntArray
import androidx.annotation.ChecksSdkIntAtLeast
import androidx.annotation.RequiresApi
import app.mobile.core.HostAddress
import app.mobile.core.HostMode
import app.mobile.core.HotspotBand
import app.mobile.core.HotspotWish
import app.mobile.core.PhoneAddress
import app.mobile.core.WifiNetwork
import dagger.hilt.android.qualifiers.ApplicationContext
import java.net.Inet4Address
import java.net.NetworkInterface
import java.net.SocketException
import javax.inject.Inject
import javax.inject.Singleton
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException
import kotlinx.coroutines.suspendCancellableCoroutine

/** Android refused the hotspot of this app. */
class HotspotRefused(val reason: Int?, cause: Throwable? = null) : Exception("reason $reason", cause)

/** The network of the devices, as hosting needs it. */
interface HostNetwork {
    suspend fun start(wish: HotspotWish, onStopped: () -> Unit): WifiNetwork
    fun stop()
    fun addresses(mode: HostMode): List<PhoneAddress>
}

/** The hotspot that an app may turn on by itself, and the addresses of the phone. */
@Singleton
class Hotspot @Inject constructor(@ApplicationContext private val context: Context) : HostNetwork {
    private var reservation: LocalOnlyHotspotReservation? = null

    /** Turns it on. [onStopped] is called if Android turns it off later. */
    @SuppressLint("MissingPermission") // the screen asks for it, and a refusal is reported
    override suspend fun start(wish: HotspotWish, onStopped: () -> Unit): WifiNetwork = suspendCancellableCoroutine { waiting ->
        stop()
        val callback = object : LocalOnlyHotspotCallback() {
            override fun onStarted(r: LocalOnlyHotspotReservation) {
                if (!waiting.isActive) { r.close(); return }
                reservation = r
                waiting.resume(describe(r))
            }

            override fun onStopped() { reservation = null; onStopped() }
            override fun onFailed(reason: Int) { if (waiting.isActive) waiting.resumeWithException(HotspotRefused(reason)) }
        }
        try {
            val wifi = context.getSystemService(WifiManager::class.java)
            if (canChooseBand && (wish.band != HotspotBand.AUTO || wish.hasNetwork)) {
                wifi.startLocalOnlyHotspotWithConfiguration(configuration(wish), context.mainExecutor, callback)
            } else {
                wifi.startLocalOnlyHotspot(callback, Handler(Looper.getMainLooper()))
            }
        } catch (e: RuntimeException) { // no permission, location is off, or another app has it
            waiting.resumeWithException(HotspotRefused(null, e))
        }
    }

    override fun stop() {
        reservation?.close()
        reservation = null
    }

    /** The addresses that devices could use now, the likely one first. */
    override fun addresses(mode: HostMode): List<PhoneAddress> {
        val wifi = mutableSetOf<String>()
        val other = mutableSetOf<String>()
        val manager = context.getSystemService(ConnectivityManager::class.java)
        @Suppress("DEPRECATION") // the replacement only tells about changes
        for (network in manager.allNetworks) {
            val name = manager.getLinkProperties(network)?.interfaceName ?: continue
            val capabilities = manager.getNetworkCapabilities(network) ?: continue
            val isWifi = capabilities.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) && !capabilities.hasTransport(NetworkCapabilities.TRANSPORT_VPN)
            (if (isWifi) wifi else other) += name
        }
        return HostAddress.candidates(mode, all(), wifi, other)
    }

    companion object {
        /** From Android 11 an app can read whether its hotspot is hidden. No version lets it choose that. */
        fun describe(r: LocalOnlyHotspotReservation): WifiNetwork = if (Build.VERSION.SDK_INT >= 30) {
            val c = r.softApConfiguration
            @Suppress("DEPRECATION") // the replacement needs Android 13 and returns the name with quotes
            WifiNetwork(c.ssid.orEmpty(), c.passphrase.orEmpty(), c.isHiddenSsid)
        } else {
            @Suppress("DEPRECATION")
            r.wifiConfiguration.let { WifiNetwork(it?.SSID.orEmpty(), it?.preSharedKey.orEmpty(), it?.hiddenSSID ?: false) }
        }

        fun all(): List<PhoneAddress> = try {
            NetworkInterface.getNetworkInterfaces().asSequence().flatMap { n ->
                n.inetAddresses.asSequence().filterIsInstance<Inet4Address>().map { PhoneAddress(n.name, it.hostAddress.orEmpty()) }
            }.toList()
        } catch (_: SocketException) { // the networks changed while they were read
            emptyList()
        }

        val permission =
            if (Build.VERSION.SDK_INT >= 33) Manifest.permission.NEARBY_WIFI_DEVICES else Manifest.permission.ACCESS_FINE_LOCATION

        @get:ChecksSdkIntAtLeast(api = 36)
        val canChooseBand get() = Build.VERSION.SDK_INT >= 36

        val canChooseNetwork get() = Build.VERSION.SDK_INT >= 36 && Build.VERSION.SDK_INT_FULL >= Build.VERSION_CODES_FULL.BAKLAVA_1

        @RequiresApi(36)
        private fun configuration(wish: HotspotWish): SoftApConfiguration {
            val builder = SoftApConfiguration.Builder()
            val band = if (wish.band == HotspotBand.GHZ_5) SoftApConfiguration.BAND_5GHZ else SoftApConfiguration.BAND_2GHZ
            if (wish.band != HotspotBand.AUTO) builder.setChannels(SparseIntArray().apply { put(band, 0) }) // any channel of it
            if (Build.VERSION.SDK_INT_FULL >= Build.VERSION_CODES_FULL.BAKLAVA_1 && wish.hasNetwork) {
                builder.setWifiSsid(WifiSsid.fromBytes(wish.name.toByteArray()))
                builder.setPassphrase(wish.password, SoftApConfiguration.SECURITY_TYPE_WPA2_PSK)
            }
            return builder.build()
        }
    }
}
