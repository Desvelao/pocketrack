package app.mobile.core

import kotlinx.serialization.KSerializer
import kotlinx.serialization.Serializable
import kotlinx.serialization.descriptors.PrimitiveKind
import kotlinx.serialization.descriptors.PrimitiveSerialDescriptor
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder
import kotlinx.serialization.json.Json

/** Reads the agent's answers. Fields added by a newer agent are ignored, and null stands for the default. */
val AgentJson = Json {
    ignoreUnknownKeys = true
    // An empty list of the agent can arrive as null.
    coerceInputValues = true
}

@Serializable
data class AgentStatus(
    val version: String,
    val uptimeSeconds: Long = 0,
    val diskFree: Long = 0,
    val diskTotal: Long = 0,
    val udocker: Boolean = false,
)

@Serializable(with = ServerStateSerializer::class)
enum class ServerState {
    STOPPED, WAITING, INSTALLING, STARTING, RUNNING, UNHEALTHY, RESTARTING, STOPPING, FAILED, DONE, UNKNOWN;

    /** The user wants it to run, so the main action is to stop it. */
    val isOn get() = this in setOf(INSTALLING, STARTING, RUNNING, UNHEALTHY, RESTARTING)
    val canStart get() = this == STOPPED || this == FAILED
    val canEdit get() = canStart
}

internal object ServerStateSerializer : KSerializer<ServerState> {
    override val descriptor = PrimitiveSerialDescriptor("ServerState", PrimitiveKind.STRING)
    override fun serialize(encoder: Encoder, value: ServerState) = encoder.encodeString(value.name.lowercase())
    override fun deserialize(decoder: Decoder): ServerState {
        val name = decoder.decodeString()
        return ServerState.entries.find { it.name.lowercase() == name } ?: ServerState.UNKNOWN
    }
}

@Serializable
data class Issue(val level: String, val code: String, val message: String) {
    val isBlocking get() = level == "blocked"

    /** The text cannot be read at all, so it cannot be saved either. */
    val isSyntax get() = code == "syntax"
}

/** A container of a Compose project. */
@Serializable
data class Service(
    val name: String,
    val state: ServerState = ServerState.UNKNOWN,
    val image: String = "",
    /** The image has to be imported. */
    val missing: Boolean = false,
    val port: Int = 0,
    val lastError: String? = null,
    /** It runs another build than the one that has the name of its image now. */
    val outdated: Boolean = false,
)

@Serializable
data class Server(
    val id: String,
    val name: String,
    val runtime: String = "native",
    val port: Int = 0,
    /** Devices reach [port] over UDP, which no browser can open. */
    val udp: Boolean = false,
    val join: String? = null,
    /** http or https, whatever answered. Empty if it is not known. */
    val scheme: String = "",
    val state: ServerState = ServerState.UNKNOWN,
    val startedAt: String? = null,
    val restarts: Int = 0,
    val lastError: String? = null,
    val issues: List<Issue> = emptyList(),
    val manifest: String? = null,
    val services: List<Service> = emptyList(),
    /** The service that the server is for, whose log comes without asking for one. */
    val main: String = "",
    /** It gets a certificate of this phone. */
    val tls: Boolean = false,
    /** Percent of one processor core. Measured only while somebody looks. */
    val cpu: Double = 0.0,
    val memory: Long = 0,
    val source: GitSource? = null,
) {
    val isCompose get() = runtime == "compose"
    val isOutdated get() = services.any { it.outdated }
}

/** The repository that a Compose project comes from. */
@Serializable
data class GitSource(val url: String, val branch: String = "", val commit: String = "")

/** The agent's answer to a request that it refuses. */
@Serializable
data class Problem(val error: String, val issues: List<Issue> = emptyList())
