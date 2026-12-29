package app.mobile.core

import java.text.Normalizer
import kotlinx.serialization.json.JsonPrimitive

/** What the user fills in to add a native server. */
data class ServerForm(
    val name: String = "",
    val start: String = "",
    val port: String = "",
    val folder: String = "",
    val install: String = "",
    val health: String = "",
    /** The Linux distribution that it runs in, such as debian:stable. Empty for Termux itself. */
    val distro: String = "",
    /** Devices reach the port over UDP. */
    val udp: Boolean = false,
) {
    enum class Field { NAME, START, PORT, FOLDER, HEALTH, DISTRO }

    val id: String get() = idFrom(name)

    /** The fields that must be corrected. The agent checks everything again. */
    fun errors(): Set<Field> = buildSet {
        if (id.isEmpty()) add(Field.NAME)
        if (start.isBlank()) add(Field.START)
        if (port.trim().toIntOrNull().let { it == null || it !in 1024..65535 || it == AGENT_PORT }) add(Field.PORT)
        if (folder.isNotBlank() && !folder.trim().let { it == "~" || it.startsWith("~/") || it.startsWith("/") }) {
            add(Field.FOLDER)
        }
        if (!udp && health.isNotBlank() && !health.trim().startsWith("/")) add(Field.HEALTH)
        if (distro.isNotEmpty() && !distro.trim().matches(image)) add(Field.DISTRO)
    }

    /** Values are written as JSON strings, which are valid YAML, so no text can change the structure. */
    fun toManifest(): String = buildString {
        fun line(key: String, value: String) {
            if (value.isNotBlank()) appendLine("$key: ${JsonPrimitive(value.trim())}")
        }
        line("id", id)
        line("name", name)
        appendLine(if (distro.isBlank()) "runtime: native" else "runtime: distro")
        line("distro", distro)
        line("dir", folder)
        val steps = install.lines().filter { it.isNotBlank() }
        if (steps.isNotEmpty()) {
            appendLine("install:")
            steps.forEach { appendLine("  - ${JsonPrimitive(it.trim())}") }
        }
        line("start", start)
        appendLine("port: ${port.trim()}")
        if (udp) appendLine("protocol: udp") else line("health", health)
    }

    companion object {
        const val AGENT_PORT = 7070
        private val image = Regex("[a-z0-9][a-z0-9._/-]*(:[A-Za-z0-9_][A-Za-z0-9_.-]*)?")

        fun idFrom(name: String): String {
            var id = latin(name)
            // A name without Latin letters, such as "Сервер". The same name always gives the same id.
            if (id.isEmpty() && name.any(Char::isLetterOrDigit)) id = "server-${Integer.toHexString(name.trim().hashCode())}"
            // The setup test has this one: its server is not listed, and the next test deletes it.
            return if (id == TestServer.ID) "$id-2" else id
        }

        private fun latin(name: String): String = Normalizer.normalize(name, Normalizer.Form.NFD)
            .lowercase()
            .replace(Regex("\\p{M}+"), "")
            .replace(Regex("[^a-z0-9]+"), "-")
            .trim('-')
            .take(40)
            .trimEnd('-')
    }
}

/** The small server, built into the agent, that proves that the setup works. */
object TestServer {
    const val ID = "setup-test"
    const val PORT = 8099
    const val MANIFEST = "id: $ID\nname: Setup test\nstart: exec \"\$AGENT_BIN\" testserver\nport: $PORT\nhealth: /health\n"
}
