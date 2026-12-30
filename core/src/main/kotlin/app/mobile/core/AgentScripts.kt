package app.mobile.core

/** The scripts that Termux runs. They are sent through standard input, so nothing in them shows up in process lists. */
object AgentScripts {
    private val folderName = Regex("[a-z0-9]+(-[a-z0-9]+)*")
    private val applicationId = Regex("[A-Za-z0-9_]+(\\.[A-Za-z0-9_]+)*")
    private val hex = Regex("[0-9a-f]+")

    /** The folder in the home of Termux that is named after the app, with the rule of the file name of its builds. */
    fun folder(appName: String): String =
        appName.replace("'", "").replace(Regex("[^A-Za-z0-9]+"), "-").trim('-').lowercase().ifEmpty { "app" }

    /** Printed by [probe]; its arrival means that Termux accepts commands from this app. */
    const val PROBE_REPLY = "termux-ready"
    val probe = "echo $PROBE_REPLY\n"

    /**
     * Downloads the agent from this app into [folder], checks it and puts it in place of an older one. It prints the
     * certificate of the agent: the result of a command comes from Termux, so no other app can put its own there.
     *
     * If an earlier installation used another folder (the app had another name, or was version 0.1.0), its servers and
     * agent are stopped, or they would hold the ports with no way to reach them. Its files stay.
     */
    fun install(folder: String, appId: String, port: Int, path: String, sha256: String, token: String): String {
        require(folder.matches(folderName) && appId.matches(applicationId))
        require(port in 1..65535 && path.matches(hex) && sha256.matches(hex) && sha256.length == 64)
        require(token.matches(hex) && token.length >= 32)
        return """
            set -eu
            umask 077
            root="${'$'}HOME/$folder"
            dir="${'$'}root/agent"
            mkdir -p "${'$'}dir"
            cd "${'$'}dir"
            curl -fsS --max-time 60 -o agent.new "http://127.0.0.1:$port/$path"
            echo "$sha256  agent.new" | sha256sum -c - > /dev/null
            chmod 700 agent.new
            record="${'$'}HOME/.config/$appId/folder"
            old=${'$'}(cat "${'$'}record" 2>/dev/null || echo "${'$'}HOME/$FIRST_FOLDER")
            if [ -x "${'$'}old/agent/agent" ] && ! [ "${'$'}old" -ef "${'$'}root" ]; then
              ./agent.new stop-servers "${'$'}old" >&2 || echo "The servers in ${'$'}old could not be stopped." >&2
              "${'$'}old/agent/agent" stop >&2 || true
            fi
            mkdir -p "${'$'}{record%/*}"
            printf %s "${'$'}root" > "${'$'}record"
            if [ -x agent ]; then ./agent stop; fi
            mv -f agent.new agent
            printf %s "$token" > token
            ./agent cert
        """.trimIndent() + "\n"
    }

    /**
     * Keeps the processor of the phone awake for Termux, or lets it sleep again. Android tells no other app whether the
     * lock is held. [run] takes it each time the agent starts.
     */
    const val WAKE_LOCK = "termux-wake-lock\n"
    const val WAKE_UNLOCK = "termux-wake-unlock\n"

    /** Where version 0.1.0 put everything. It left no note of it in Termux. */
    private const val FIRST_FOLDER = "phone-server-host"

    /** How [run] ends when there is no agent, for example after Termux was installed again. */
    const val MISSING_EXIT = 66

    /**
     * Runs until the agent ends. Termux keeps itself alive while a command runs, so the agent must not be sent to the
     * background here. Without [wakeLock] the phone may sleep while the agent runs.
     */
    fun run(folder: String, wakeLock: Boolean = true): String {
        require(folder.matches(folderName))
        return """
            cd "${'$'}HOME/$folder/agent" && [ -x agent ] || exit $MISSING_EXIT
            ${if (wakeLock) "termux-wake-lock || true" else ":"}
            if [ "${'$'}(wc -c < agent.log 2>/dev/null || echo 0)" -gt 1000000 ]; then mv -f agent.log agent.log.1; fi
            ./agent serve >> agent.log 2>&1 < /dev/null
            code=${'$'}?
            tail -n 5 agent.log
            exit ${'$'}code
        """.trimIndent() + "\n"
    }

    /** Ends the agent, which leaves servers as they are, and lets the phone sleep. */
    fun stop(folder: String): String {
        require(folder.matches(folderName))
        return """
            cd "${'$'}HOME/$folder/agent" && ./agent stop || exit 1
            termux-wake-unlock
        """.trimIndent() + "\n"
    }

    /**
     * Ends the agent alone. With [keepAwake], for servers that run, it first takes the wake lock: Termux stops, and
     * Android ends all that runs in it, when no command runs and no lock is held. Else it lets the phone sleep.
     */
    fun stopAgent(folder: String, keepAwake: Boolean): String {
        require(folder.matches(folderName))
        return listOfNotNull(
            "cd \"${'$'}HOME/$folder/agent\" || exit 1",
            "termux-wake-lock || exit 1".takeIf { keepAwake },
            "./agent stop || exit 1",
            "termux-wake-unlock".takeUnless { keepAwake },
        ).joinToString("\n", postfix = "\n")
    }

    /** What the user pastes into Termux once. The last value of a repeated setting counts. */
    const val ALLOW_EXTERNAL_APPS =
        "mkdir -p ~/.termux && printf '\\nallow-external-apps=true\\n' >> ~/.termux/termux.properties"

    /** For Android 12 and 13, from a PC. */
    const val ADB_CHILD_PROCESSES =
        "adb shell settings put global settings_enable_monitor_phantom_procs false"
}
