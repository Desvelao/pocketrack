package app.mobile.agent

import java.io.File
import java.nio.file.Files
import java.security.KeyStore
import java.util.Base64
import javax.net.ssl.KeyManagerFactory
import javax.net.ssl.SSLContext

/** A certificate for 127.0.0.1 as the agent has one, made for the test so that no key is kept in the project. */
class TestCertificate {
    val context: SSLContext
    val pem: String

    init {
        val folder = Files.createTempDirectory("tls").toFile()
        val file = File(folder, "key.p12")
        val password = "for-this-test"
        val keytool = File(System.getProperty("java.home"), "bin/keytool").path
        val made = ProcessBuilder(
            keytool, "-genkeypair", "-keystore", file.path, "-storetype", "PKCS12", "-storepass", password,
            "-alias", "agent", "-keyalg", "EC", "-groupname", "secp256r1", "-validity", "2", "-dname", "CN=Agent", "-ext", "san=ip:127.0.0.1",
        ).redirectErrorStream(true).start()
        check(made.inputStream.readBytes().let { made.waitFor() } == 0) { "keytool failed" }
        val keys = KeyStore.getInstance("PKCS12").apply { file.inputStream().use { load(it, password.toCharArray()) } }
        val managers = KeyManagerFactory.getInstance(KeyManagerFactory.getDefaultAlgorithm()).apply { init(keys, password.toCharArray()) }
        context = SSLContext.getInstance("TLS").apply { init(managers.keyManagers, null, null) }
        val text = Base64.getMimeEncoder(64, "\n".toByteArray()).encodeToString(keys.getCertificate("agent").encoded)
        pem = "-----BEGIN CERTIFICATE-----\n$text\n-----END CERTIFICATE-----\n"
        folder.deleteRecursively()
    }
}
