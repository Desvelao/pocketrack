package app.mobile.core

import com.google.zxing.EncodeHintType
import com.google.zxing.qrcode.decoder.ErrorCorrectionLevel
import com.google.zxing.qrcode.encoder.Encoder

/** How devices reach this phone. */
enum class HostMode {
    /** The hotspot that the user turns on in the settings of Android. */
    SYSTEM,

    /** A hotspot that this app turns on. Android chooses its name and password, and it has no internet. */
    APP,

    /** Everybody is in the same Wi-Fi already. */
    WIFI,
}

/** What somebody needs to join a Wi-Fi network. An empty password means that it is open. */
data class WifiNetwork(val name: String, val password: String, val hidden: Boolean = false) {
    /** Between 8 and 63 characters, as Android and WPA want it. */
    val isComplete get() = name.isNotBlank() && name.toByteArray().size <= 32 && (password.isEmpty() || password.length in 8..63)

    /** The text that phone cameras understand. A hidden network is only found if the text says so. */
    fun toQrText(): String = buildString {
        append("WIFI:T:").append(if (password.isEmpty()) "nopass" else "WPA").append(";S:").append(escape(name)).append(';')
        if (password.isNotEmpty()) append("P:").append(escape(password)).append(';')
        if (hidden) append("H:true;")
        append(';')
    }

    private fun escape(text: String) = text.replace(Regex("""[\\;,":]""")) { "\\" + it.value }
}

enum class HotspotBand { AUTO, GHZ_2, GHZ_5 }

/** What the user wants for the hotspot of the app. Blank texts leave the choice to Android. */
data class HotspotWish(val name: String = "", val password: String = "", val band: HotspotBand = HotspotBand.AUTO) {
    /** Both or none: Android does not make half of them up. */
    val hasNetwork get() = name.isNotBlank() && password.isNotEmpty()
    val isValid get() = name.isBlank() && password.isEmpty() || hasNetwork && WifiNetwork(name, password).isComplete
}

/** The black and white squares of a QR code. */
class QrCode private constructor(val size: Int, private val dark: (Int, Int) -> Boolean) {
    fun isDark(x: Int, y: Int) = dark(x, y)

    companion object {
        fun of(text: String): QrCode {
            val hints = mapOf(EncodeHintType.CHARACTER_SET to "UTF-8")
            val matrix = Encoder.encode(text, ErrorCorrectionLevel.M, hints).matrix
            return QrCode(matrix.width) { x, y -> matrix[x, y].toInt() == 1 }
        }
    }
}

/** An IPv4 address of this phone. */
data class PhoneAddress(val network: String, val address: String)

object HostAddress {
    // Networks of the mobile operator, of VPNs and of the phone itself, by the names that Android gives them.
    private val never = Regex("^(lo|rmnet|r_rmnet|ccmni|pdp|ppp|tun|tap|wg|ipsec|dummy|v4-|clat|rndis|ncm|usb|bt-pan).*")

    fun isPrivate(address: String): Boolean {
        val p = address.split('.').map { it.toIntOrNull() ?: return false }
        return p.size == 4 && p.all { it in 0..255 } &&
            (p[0] == 10 || p[0] == 192 && p[1] == 168 || p[0] == 172 && p[1] in 16..31)
    }

    /**
     * The addresses that devices could use, the likely one first.
     *
     * @param all every address of the phone
     * @param wifi names of networks where the phone is a guest
     * @param other names of networks that Android knows as something else, such as mobile data
     */
    fun candidates(mode: HostMode, all: List<PhoneAddress>, wifi: Set<String>, other: Set<String>): List<PhoneAddress> {
        val usable = all.filter { isPrivate(it.address) && it.network !in other && !never.matches(it.network) }.distinct()
        return when (mode) {
            HostMode.WIFI -> usable.filter { it.network in wifi }
            // Android does not count its own hotspot as a network that it is connected to.
            HostMode.SYSTEM, HostMode.APP -> usable.filter { it.network !in wifi }
                .sortedBy { a -> listOf("ap", "swlan", "softap", "wlan").indexOfFirst { a.network.startsWith(it) }.let { if (it < 0) 9 else it } }
        }
    }
}

/** The protocol in the settings of a server, if its link leads to the server itself and not to something in front of it. */
private fun Server.joinScheme(): String? {
    val link = Regex("(https?)://[^/?#]*?(?::([0-9]+))?(?:[/?#].*)?").matchEntire(join.orEmpty().trim()) ?: return null
    val scheme = link.groupValues[1]
    val port = link.groupValues[2].toIntOrNull() ?: if (scheme == "https") 443 else 80
    return scheme.takeIf { port == this.port }
}

/** The protocol that the settings promise, if the server answers with the other one. Null if everything fits. */
val Server.wrongScheme: String? get() = joinScheme()?.takeIf { scheme.isNotEmpty() && it != scheme }

/** The address of a server for a browser at [address], with the protocol that works. */
fun Server.linkAt(address: String): String {
    val link = join?.trim()?.takeIf { it.isNotEmpty() }?.replace("{host_ip}", address)
        ?: return if (udp) "$address:$port" else "${scheme.ifEmpty { "http" }}://$address:$port"
    return wrongScheme?.let { scheme + link.removePrefix(it) } ?: link
}

/** A UDP server is opened by its own client, unless its settings name a web page. */
val Server.opensInBrowser: Boolean get() = !udp || join.orEmpty().trim().startsWith("http")

/** The address for this phone itself. */
val Server.localLink get() = linkAt("127.0.0.1")

/** What keeps hosting from working. */
enum class HostProblem { HOTSPOT_REFUSED, HOTSPOT_STOPPED, AGENT }

/** What the host has to hear about, also with the screen off. */
enum class HostAlert {
    HOTSPOT_REFUSED, HOTSPOT_STOPPED, AGENT, REFUSED, FAILED, UNHEALTHY;

    /** It can be gone again a moment later, so it is only worth an alert if it stays. */
    val mayPass: Boolean get() = this == AGENT || this == UNHEALTHY
}

fun hostAlert(problem: HostProblem?, server: ServerState?, refused: Boolean = false): HostAlert? = when {
    problem == HostProblem.HOTSPOT_REFUSED -> HostAlert.HOTSPOT_REFUSED
    problem == HostProblem.HOTSPOT_STOPPED -> HostAlert.HOTSPOT_STOPPED
    problem == HostProblem.AGENT -> HostAlert.AGENT
    refused -> HostAlert.REFUSED
    server == ServerState.FAILED -> HostAlert.FAILED
    server == ServerState.UNHEALTHY -> HostAlert.UNHEALTHY
    else -> null
}
