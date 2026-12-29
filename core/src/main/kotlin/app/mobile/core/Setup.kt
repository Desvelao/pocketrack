package app.mobile.core

/** The steps of the setup wizard, in order. The permission comes first because checking [EXTERNAL_APPS] needs it. */
enum class SetupStep { TERMUX, PERMISSION, EXTERNAL_APPS, AGENT, BATTERY, CHILD_PROCESSES, TEST }

/** What is known about this phone. */
data class SetupFacts(
    val sdk: Int,
    val termuxInstalled: Boolean = false,
    val permissionGranted: Boolean = false,
    val externalAppsAllowed: Boolean = false,
    val agentOnline: Boolean = false,
    val batteryUnrestricted: Boolean = false,
    /** The user goes on although Android still limits Termux: some phones have no setting that changes it. */
    val batterySkipped: Boolean = false,
    /** Android does not let apps read this setting, so the user confirms it. */
    val childProcessesConfirmed: Boolean = false,
    val testPassed: Boolean = false,
)

enum class ChildProcessHelp { NOT_NEEDED, ADB, DEVELOPER_OPTIONS }

object Setup {
    /** Android 12 added "Unrestricted" to the settings of an app. Before, there is only the list of battery optimisation. */
    fun batteryIsInAppSettings(sdk: Int): Boolean = sdk >= 31

    /** Android 12 brought the limit, Android 14 a switch for it. */
    fun childProcessHelp(sdk: Int): ChildProcessHelp = when {
        sdk < 31 -> ChildProcessHelp.NOT_NEEDED
        sdk < 34 -> ChildProcessHelp.ADB
        else -> ChildProcessHelp.DEVELOPER_OPTIONS
    }

    fun isDone(step: SetupStep, facts: SetupFacts): Boolean = when (step) {
        SetupStep.TERMUX -> facts.termuxInstalled
        SetupStep.PERMISSION -> facts.termuxInstalled && facts.permissionGranted
        // An agent that answers proves the steps before it.
        SetupStep.EXTERNAL_APPS -> facts.externalAppsAllowed || facts.agentOnline
        SetupStep.AGENT -> facts.agentOnline
        SetupStep.BATTERY -> facts.batteryUnrestricted || facts.batterySkipped
        SetupStep.CHILD_PROCESSES ->
            facts.childProcessesConfirmed || childProcessHelp(facts.sdk) == ChildProcessHelp.NOT_NEEDED
        SetupStep.TEST -> facts.testPassed
    }

    /** The first step that is not done, or null when the phone is ready. */
    fun current(facts: SetupFacts): SetupStep? = SetupStep.entries.firstOrNull { !isDone(it, facts) }
}
