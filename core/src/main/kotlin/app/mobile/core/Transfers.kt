package app.mobile.core

import java.io.ByteArrayInputStream
import java.io.IOException
import java.util.zip.GZIPInputStream
import kotlinx.serialization.Serializable

/** What a file that the user wants to import is. */
enum class FileKind {
    IMAGE, BACKUP, BUNDLE;

    companion object {
        /** So many bytes from the start of a file are enough to tell. */
        const val START = 16 * 1024
        private const val AGE = "age-encryption.org/v1"
        private const val HEAD = "bundle.json"

        /** Everything unknown counts as an image: the agent says what is wrong with it. */
        fun of(start: ByteArray): FileKind {
            if (start.decodeToString(0, minOf(start.size, AGE.length)) == AGE) return BACKUP
            if (start.size < 2 || start[0] != 0x1f.toByte() || start[1] != 0x8b.toByte()) return IMAGE
            val name = ByteArray(HEAD.length + 1)
            var n = 0
            try {
                val input = GZIPInputStream(ByteArrayInputStream(start))
                while (n < name.size) {
                    val read = input.read(name, n, name.size - n)
                    if (read < 0) break
                    n += read
                }
            } catch (_: IOException) { } // the rest of the file is not there
            return if (name.decodeToString(0, n) == HEAD + "\u0000") BUNDLE else IMAGE
        }
    }
}

/** A backup or a bundle that the agent has read and that waits for the user's decision. */
@Serializable
data class RestoreOffer(
    val token: String,
    val kind: String = "",
    val id: String,
    val name: String,
    val runtime: String = "native",
    val created: String = "",
    val size: Long = 0,
    /** A server has this id. */
    val exists: Boolean = false,
    /** Private values that a bundle does not have. */
    val ask: List<String> = emptyList(),
    val images: List<String> = emptyList(),
    /** The images of a bundle, which wait in the list of images. */
    val upload: String = "",
) {
    val isBundle get() = kind == "bundle"
}

@Serializable
data class RestoreDecision(val id: String, val name: String, val replace: Boolean, val values: Map<String, String> = emptyMap())

@Serializable
data class BackupRequest(val password: String) {
    companion object {
        const val MIN_PASSWORD = 8
    }
}

/** What a backup of a native server would leave out. */
@Serializable
data class BackupGaps(
    /** A folder that is not saved at all, because nothing in it is named as data. Empty if there is none. */
    val dir: String = "",
    /** Data that is not there. */
    val missing: List<String> = emptyList(),
)

/** What a bundle would have. */
@Serializable
data class BundleContents(
    val files: List<String> = emptyList(),
    /** Variables whose values are left out. */
    val hidden: List<String> = emptyList(),
    /** Files that still have something that looks private. */
    val leaks: List<String> = emptyList(),
    val images: List<String> = emptyList(),
    /** Files of Compose secrets, which are not in it. */
    val left: List<String> = emptyList(),
    /** Folders in it that a container can write to, so that they may have saved data. */
    val writable: List<String> = emptyList(),
)

@Serializable
data class DownloadRequest(val name: String, val user: String = "", val token: String = "")

/** Lets a PC send one image. */
@Serializable
data class PushCode(val code: String, val expires: String)

@Serializable
data class GitRequest(val id: String, val name: String, val url: String, val branch: String = "") {
    val isComplete get() = id.isNotEmpty() && url.startsWith("https://") && url.length > 10
}

@Serializable
data class GitJob(
    val id: String,
    val state: String,
    val error: String = "",
    /** Files that the user changed, so they were not updated. */
    val kept: List<String> = emptyList(),
    val log: String = "",
) {
    val isRunning get() = state == "running"
    val hasFailed get() = state == "failed"
    val isCancelled get() = error == "cancelled"
}

@Serializable
data class ServerSpace(val id: String, val name: String, val containers: Long = 0, val files: Long = 0, val logs: Long = 0)

@Serializable
data class Leftover(val name: String, val size: Long = 0)

/** What the servers need in the storage, and what no server needs. */
@Serializable
data class StorageView(
    val servers: List<ServerSpace> = emptyList(),
    val images: List<DockerImage> = emptyList(),
    val containers: List<Leftover> = emptyList(),
)

@Serializable
data class CleanupRequest(val images: List<String>, val containers: List<String>)
