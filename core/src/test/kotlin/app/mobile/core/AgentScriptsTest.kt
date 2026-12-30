package app.mobile.core

import java.nio.file.Files
import java.security.MessageDigest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assert.assertFalse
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
        assertEquals(AgentScripts.MISSING_EXIT, run(AgentScripts.run("my-app")))
        // A folder without the program, as an interrupted installation leaves it.
        home.resolve("my-app/agent").mkdirs()
        assertEquals(AgentScripts.MISSING_EXIT, run(AgentScripts.run("my-app")))
        home.deleteRecursively()
    }

    @Test
    fun theAgentStartsWithOrWithoutTheWakeLock() {
        fake("app/agent/agent", "agent")
        val lock = home.resolve("bin/termux-wake-lock")
        lock.parentFile!!.mkdirs()
        lock.writeText("#!/bin/sh\necho lock >> \"\$HOME/calls\"\n")
        lock.setExecutable(true)
        for ((wakeLock, calls) in listOf(true to listOf("lock", "agent serve"), false to listOf("agent serve"))) {
            home.resolve("calls").delete()
            assertEquals(0, run("PATH=\"\$HOME/bin:\$PATH\"\n" + AgentScripts.run("app", wakeLock)))
            // The agent writes to its log, so the fake notes itself in the file of the calls.
            assertEquals(calls, home.resolve("calls").readLines())
        }
        home.deleteRecursively()
    }

    @Test
    fun theFolderIsNamedAfterTheApp() {
        assertEquals("my-apps-2", AgentScripts.folder(" My App's... 2! "))
        assertEquals("app", AgentScripts.folder("../"))
    }

    /** A program that notes how it was called, in place of the agent. */
    private fun fake(path: String, name: String) = home.resolve(path).apply {
        parentFile!!.mkdirs()
        writeText("#!/bin/sh\necho \"$name \$*\" >> \"\$HOME/calls\"\n")
        setExecutable(true)
    }

    @Test
    fun theFolderOfAnEarlierInstallationIsStoppedAndKept() {
        val new = fake("new-agent", "new")
        // curl gives the new agent.
        val curl = home.resolve("bin/curl")
        curl.parentFile!!.mkdirs()
        curl.writeText("#!/bin/sh\nwhile [ \"\$1\" != -o ]; do shift; done\ncp '${new.path}' \"\$2\"\n")
        curl.setExecutable(true)
        val sha = MessageDigest.getInstance("SHA-256").digest(new.readBytes()).joinToString("") { "%02x".format(it) }
        fun install(folder: String): List<String> {
            home.resolve("calls").delete()
            val script = AgentScripts.install(folder, "a.b", 5000, "c0de", sha, "0".repeat(32))
            assertEquals(0, run("PATH=\"\$HOME/bin:\$PATH\"\n$script"))
            return home.resolve("calls").readLines()
        }
        fake("phone-server-host/agent/agent", "first")
        val first = home.resolve("phone-server-host").path
        assertEquals(listOf("new stop-servers $first", "first stop", "new cert"), install("one"))
        assertEquals(home.resolve("one").path, home.resolve(".config/a.b/folder").readText())
        // The same folder again: only its own agent is replaced.
        assertEquals(listOf("new stop", "new cert"), install("one"))
        // The app got another name.
        assertEquals(listOf("new stop-servers ${home.resolve("one").path}", "new stop", "new cert"), install("two"))
        assertTrue(home.resolve("one/agent/agent").exists())
        home.deleteRecursively()
    }

    @Test
    fun `stopping the agent alone holds the wake lock before it ends`() {
        val awake = AgentScripts.stopAgent("app", keepAwake = true)
        assertTrue(awake.indexOf("termux-wake-lock") in 0 until awake.indexOf("./agent stop"))
        assertFalse(awake.contains("unlock"))
        assertTrue(AgentScripts.stopAgent("app", keepAwake = false).endsWith("./agent stop || exit 1\ntermux-wake-unlock\n"))
    }
}
