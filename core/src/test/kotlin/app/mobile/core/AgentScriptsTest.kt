package app.mobile.core

import java.nio.file.Files
import org.junit.Assert.assertEquals
import org.junit.Test

class AgentScriptsTest {
    private val home = Files.createTempDirectory("home").toFile()

    private fun run(script: String): Int {
        val process = ProcessBuilder("bash").apply { environment()["HOME"] = home.path }.redirectErrorStream(true).start()
        process.outputStream.bufferedWriter().use { it.write(script) }
        process.inputStream.readBytes()
        return process.waitFor()
    }

    @Test
    fun aMissingAgentIsToldApart() {
        assertEquals(AgentScripts.MISSING_EXIT, run(AgentScripts.run))
        // A folder without the program, as an interrupted installation leaves it.
        home.resolve("phone-server-host/agent").mkdirs()
        assertEquals(AgentScripts.MISSING_EXIT, run(AgentScripts.run))
        home.deleteRecursively()
    }
}
