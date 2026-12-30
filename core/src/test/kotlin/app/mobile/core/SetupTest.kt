package app.mobile.core

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertFalse
import kotlin.test.assertNull

class SetupTest {
    @Test
    fun stepsFollowEachOther() {
        var facts = SetupFacts(sdk = 35)
        val changes = listOf<(SetupFacts) -> SetupFacts>(
            { it.copy(termuxInstalled = true) },
            { it.copy(permissionGranted = true) },
            { it.copy(externalAppsAllowed = true) },
            { it.copy(agentOnline = true) },
            { it.copy(batteryUnrestricted = true) },
            { it.copy(childProcessesConfirmed = true) },
            { it.copy(testPassed = true) },
        )
        SetupStep.entries.zip(changes).forEach { (step, change) ->
            assertEquals(step, Setup.current(facts))
            facts = change(facts)
        }
        assertNull(Setup.current(facts))
    }

    @Test
    fun anAnsweringAgentProvesThatCommandsAreAllowed() {
        val facts = SetupFacts(sdk = 30, termuxInstalled = true, permissionGranted = true, agentOnline = true)
        assertEquals(SetupStep.BATTERY, Setup.current(facts))
    }

    @Test
    fun theBatteryStepCanBeSkipped() {
        val facts = SetupFacts(sdk = 30, termuxInstalled = true, permissionGranted = true, agentOnline = true, batterySkipped = true)
        assertEquals(SetupStep.TEST, Setup.current(facts))
        assertFalse(Setup.batteryIsInAppSettings(30))
    }

    @Test
    fun childProcessHelpDependsOnAndroid() {
        assertEquals(ChildProcessHelp.NOT_NEEDED, Setup.childProcessHelp(30))
        assertEquals(ChildProcessHelp.ADB, Setup.childProcessHelp(31))
        assertEquals(ChildProcessHelp.ADB, Setup.childProcessHelp(33))
        assertEquals(ChildProcessHelp.DEVELOPER_OPTIONS, Setup.childProcessHelp(34))
    }

    @Test
    fun installScriptOnlyAcceptsSafeValues() {
        val sha = "a".repeat(64)
        val token = "b".repeat(64)
        assertFalse("\$dir" !in AgentScripts.install("app", "a.b", 5000, "c0de", sha, token))
        assertFailsWith<IllegalArgumentException> { AgentScripts.install("app", "a.b", 5000, "x; rm", sha, token) }
        assertFailsWith<IllegalArgumentException> { AgentScripts.install("app", "a.b", 5000, "c0de", "\$(id)", token) }
        assertFailsWith<IllegalArgumentException> { AgentScripts.install("app", "a.b", 5000, "c0de", sha, "short") }
    }
}
