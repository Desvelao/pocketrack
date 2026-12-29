package app.mobile.core

import app.mobile.core.ServerForm.Field
import kotlin.test.Test
import kotlin.test.assertFalse
import kotlin.test.assertTrue
import kotlin.test.assertEquals

class ServerFormTest {
    private val valid = ServerForm(name = "My Web", start = "node server.js", port = "8080")

    @Test
    fun idComesFromTheName() {
        assertEquals("cancion-de-otono-2", ServerForm.idFrom("  Canción de otoño #2! "))
        assertEquals("", ServerForm.idFrom("🎮"))
        assertEquals("a".repeat(39), ServerForm.idFrom("a".repeat(39) + " b"))
    }

    @Test
    fun theIdOfTheSetupTestIsNotGivenAway() {
        assertEquals("setup-test-2", ServerForm.idFrom("Setup test"))
        assertEquals("setup-test-2", valid.copy(name = " setup-TEST ").id)
    }

    @Test
    fun namesWithoutLatinLettersGetAnIdToo() {
        val id = ServerForm.idFrom("Сервер")
        assertTrue(id.matches(Regex("server-[0-9a-f]+")), id)
        assertEquals(id, ServerForm.idFrom(" Сервер "))
        assertFalse(id == ServerForm.idFrom("ゲーム"))
        assertEquals(emptySet(), valid.copy(name = "ゲーム").errors())
    }

    @Test
    fun findsWrongFields() {
        assertEquals(emptySet(), valid.errors())
        assertEquals(setOf(Field.NAME, Field.START, Field.PORT), ServerForm().errors())
        listOf("80", "7070", "70000", "x").forEach { assertEquals(setOf(Field.PORT), valid.copy(port = it).errors()) }
        assertEquals(setOf(Field.FOLDER, Field.HEALTH), valid.copy(folder = "web", health = "health").errors())
    }

    @Test
    fun writesTheManifest() {
        val text = valid.copy(folder = "~/web", install = "pkg install -y nodejs\n\n npm ci ", health = "/health").toManifest()
        assertEquals(
            """
            id: "my-web"
            name: "My Web"
            runtime: native
            dir: "~/web"
            install:
              - "pkg install -y nodejs"
              - "npm ci"
            start: "node server.js"
            port: 8080
            health: "/health"
            """.trimIndent() + "\n",
            text,
        )
    }

    @Test
    fun textCannotChangeTheStructure() {
        val text = valid.copy(name = "a\": 1\nport: 1", start = "echo \"hi\" # not a comment").toManifest()
        assertEquals(5, text.trim().lines().size)
    }

    @Test
    fun udpHasNoHealthPath() {
        val form = valid.copy(udp = true, health = "nonsense")
        assertEquals(emptySet(), form.errors())
        val text = form.toManifest()
        assertTrue("protocol: udp\n" in text && "health" !in text)
    }

    @Test
    fun aUdpServerHasAnAddressInsteadOfALink() {
        val server = Server("a", "a", port = 27015, udp = true)
        assertEquals("192.168.1.2:27015", server.linkAt("192.168.1.2"))
        assertFalse(server.opensInBrowser)
        assertTrue(server.copy(join = "http://{host_ip}:8080").opensInBrowser)
    }
}
