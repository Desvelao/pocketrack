package app.mobile.core

/** The scripts that Termux runs. They are sent through standard input, so nothing in them shows up in process lists. */
object AgentScripts {
    private const val DIR = "\$HOME/phone-server-host/agent"
    private val hex = Regex("[0-9a-f]+")

    /** Printed by [probe]; its arrival means that Termux accepts commands from this app. */
    const val PROBE_REPLY = "termux-ready"
    val probe = "echo $PROBE_REPLY\n"

    /**
     * Downloads the agent from this app, checks it and puts it in place of an older one. It prints the certificate of
     * the agent: the result of a command comes from Termux, so no other app can put its own there.
     */
    fun install(port: Int, path: String, sha256: String, token: String): String {
        require(port in 1..65535 && path.matches(hex) && sha256.matches(hex) && sha256.length == 64)
        require(token.matches(hex) && token.length >= 32)
        return """
            set -eu
            umask 077
            dir="$DIR"
            mkdir -p "${'$'}dir"
            cd "${'$'}dir"
            curl -fsS --max-time 60 -o agent.new "http://127.0.0.1:$port/$path"
            echo "$sha256  agent.new" | sha256sum -c - > /dev/null
            chmod 700 agent.new
            if [ -x agent ]; then ./agent stop; fi
            mv -f agent.new agent
            printf %s "$token" > token
            ./agent cert
        """.trimIndent() + "\n"
    }

    /** How [run] ends when there is no agent, for example after Termux was installed again. */
    const val MISSING_EXIT = 66

    /**
     * Runs until the agent ends. Termux keeps itself alive while a command runs, so the agent must not be sent to the
     * background here.
     */
    val run = """
        cd "$DIR" && [ -x agent ] || exit $MISSING_EXIT
        termux-wake-lock || true
        if [ "${'$'}(wc -c < agent.log 2>/dev/null || echo 0)" -gt 1000000 ]; then mv -f agent.log agent.log.1; fi
        ./agent serve >> agent.log 2>&1 < /dev/null
        code=${'$'}?
        tail -n 5 agent.log
        exit ${'$'}code
    """.trimIndent() + "\n"

    /** What the user pastes into Termux once. The last value of a repeated setting counts. */
    const val ALLOW_EXTERNAL_APPS =
        "mkdir -p ~/.termux && printf '\\nallow-external-apps=true\\n' >> ~/.termux/termux.properties"

    /** For Android 12 and 13, from a PC. */
    const val ADB_CHILD_PROCESSES =
        "adb shell settings put global settings_enable_monitor_phantom_procs false"
}
