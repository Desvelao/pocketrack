package app.mobile.core

import com.google.zxing.BinaryBitmap
import com.google.zxing.RGBLuminanceSource
import com.google.zxing.common.HybridBinarizer
import com.google.zxing.qrcode.QRCodeReader
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertTrue

class HostingTest {
    @Test
    fun wifiTextIsEscapedAndSaysWhatIsHidden() {
        assertEquals("""WIFI:T:WPA;S:My\;net;P:a\:b\\c\"d\,e;;""", WifiNetwork("My;net", """a:b\c"d,e""").toQrText())
        assertEquals("WIFI:T:WPA;S:Net;P:12345678;H:true;;", WifiNetwork("Net", "12345678", hidden = true).toQrText())
        assertEquals("WIFI:T:nopass;S:Open;;", WifiNetwork("Open", "").toQrText())
    }

    @Test
    fun incompleteNetworks() {
        assertTrue(WifiNetwork("Net", "12345678").isComplete && WifiNetwork("Net", "").isComplete)
        assertFalse(WifiNetwork("", "12345678").isComplete || WifiNetwork("Net", "short").isComplete)
        assertFalse(WifiNetwork("é".repeat(17), "").isComplete) // 34 bytes
    }

    @Test
    fun aQrCodeCanBeReadAgain() {
        val text = WifiNetwork("Fiesta de Ángel", "contraseña;1", hidden = true).toQrText()
        val qr = QrCode.of(text)
        val scale = 4
        val side = (qr.size + 8) * scale
        val pixels = IntArray(side * side) {
            val x = it % side / scale - 4
            val y = it / side / scale - 4
            if (x in 0 until qr.size && y in 0 until qr.size && qr.isDark(x, y)) 0 else 0xFFFFFF
        }
        val image = BinaryBitmap(HybridBinarizer(RGBLuminanceSource(side, side, pixels)))
        assertEquals(text, QRCodeReader().decode(image).text)
    }

    private val all = listOf(
        PhoneAddress("lo", "127.0.0.1"), PhoneAddress("rmnet_data1", "10.20.30.40"), PhoneAddress("tun0", "10.8.0.2"),
        PhoneAddress("wlan0", "192.168.1.5"), PhoneAddress("wlan1", "192.168.43.1"), PhoneAddress("eth7", "10.0.0.9"),
    )

    @Test
    fun theHotspotIsNeitherTheWifiNorMobileData() {
        val hotspot = HostAddress.candidates(HostMode.SYSTEM, all, setOf("wlan0"), setOf("eth7"))
        assertEquals(listOf(PhoneAddress("wlan1", "192.168.43.1")), hotspot)
        assertEquals(hotspot, HostAddress.candidates(HostMode.APP, all, setOf("wlan0"), setOf("eth7")))
        assertEquals("192.168.1.5", HostAddress.candidates(HostMode.WIFI, all, setOf("wlan0"), emptySet()).single().address)
        assertEquals("ap0", HostAddress.candidates(HostMode.APP, all + PhoneAddress("ap0", "10.1.1.1"), emptySet(), emptySet()).first().network)
        assertTrue(HostAddress.candidates(HostMode.SYSTEM, all.take(4), setOf("wlan0"), emptySet()).isEmpty())
    }

    @Test
    fun onlyPrivateAddresses() {
        listOf("10.0.0.1", "172.16.0.1", "172.31.255.1", "192.168.0.1").forEach { assertTrue(HostAddress.isPrivate(it), it) }
        listOf("8.8.8.8", "172.32.0.1", "127.0.0.1", "169.254.1.1", "10.0.0", "a.b.c.d", "10.0.0.256").forEach { assertFalse(HostAddress.isPrivate(it), it) }
    }

    @Test
    fun links() {
        val server = Server("a", "A", port = 8080)
        assertEquals("http://192.168.43.1:8080", server.linkAt("192.168.43.1"))
        assertEquals("https://127.0.0.1:8080/x", server.copy(join = "https://{host_ip}:8080/x").localLink)
    }

    @Test
    fun linksUseTheProtocolThatAnswers() {
        val server = Server("a", "A", port = 8080, join = "https://{host_ip}:8080/x?a=https://b")
        assertEquals(null, server.wrongScheme) // an older agent does not say it
        assertEquals("https" to null, server.copy(scheme = "https").let { it.localLink.substringBefore(':') to it.wrongScheme })
        val plain = server.copy(scheme = "http")
        assertEquals("http://10.0.0.1:8080/x?a=https://b", plain.linkAt("10.0.0.1"))
        assertEquals("https", plain.wrongScheme)
        val secure = server.copy(join = "http://{host_ip}:8080", scheme = "https")
        assertEquals("https://127.0.0.1:8080" to "http", secure.localLink to secure.wrongScheme)
        assertEquals("https://127.0.0.1:8080", secure.copy(join = null).localLink)
        assertEquals(null, secure.copy(join = null).wrongScheme)
        // Something in front of the server may use another protocol.
        listOf("https://{host_ip}:9000/x", "https://{host_ip}", "app://{host_ip}:8080").forEach {
            val other = plain.copy(join = it)
            assertEquals(it.replace("{host_ip}", "127.0.0.1") to null, other.localLink to other.wrongScheme)
        }
    }

    @Test
    fun problemsOfHostingAreAlerts() {
        assertEquals(HostAlert.HOTSPOT_STOPPED, hostAlert(HostProblem.HOTSPOT_STOPPED, ServerState.RUNNING))
        assertEquals(HostAlert.FAILED, hostAlert(null, ServerState.FAILED))
        assertEquals(HostAlert.REFUSED, hostAlert(null, ServerState.STOPPED, refused = true))
        assertEquals(null, hostAlert(null, ServerState.RUNNING))
        assertEquals(null, hostAlert(null, null))
    }
}
