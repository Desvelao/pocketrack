package app.mobile.core

import kotlinx.serialization.Serializable

@Serializable
data class DockerImage(
    val id: String,
    val names: List<String> = emptyList(),
    /** The names that newer builds took. It can get them back. */
    val was: List<String> = emptyList(),
    val size: Long = 0,
    val usedBy: List<String> = emptyList(),
)

/** An image inside an archive that waits for the user's decision. */
@Serializable
data class FoundImage(
    val id: String,
    val names: List<String> = emptyList(),
    val arch: String = "",
    val size: Long = 0,
    /** This phone can run it. */
    val fits: Boolean = false,
)

@Serializable
data class ImageUpload(val id: String, val images: List<FoundImage> = emptyList())

/** Work of the agent that takes a while: setup, import, download or delete. */
@Serializable
data class ImageJob(
    val kind: String, val state: String, val name: String = "", val error: String = "", val log: String = "",
    /** What a download has brought so far. */
    val bytes: Long = 0, val total: Long = 0,
) {
    val isRunning get() = state == "running"
    val hasFailed get() = state == "failed"
    /** The user ended it. */
    val isCancelled get() = error == "cancelled"
}

@Serializable
data class ImagesView(
    /** Docker support is installed. */
    val ready: Boolean = false,
    val images: List<DockerImage> = emptyList(),
    val upload: ImageUpload? = null,
    val job: ImageJob? = null,
    /** Registries with a saved account. */
    val registries: List<String> = emptyList(),
)

/** What happens if an image is imported with the name that is typed now. */
sealed interface ImportEffect {
    /** Nothing: the phone has this build with this name. */
    data object Known : ImportEffect
    data class Replaces(val servers: List<String>) : ImportEffect

    /** No server uses the name, but servers use the same image with another tag. */
    data class Suggests(val names: List<String>) : ImportEffect
    data object Nothing : ImportEffect

    companion object {
        /** The tag comes after the last colon, if no slash follows: a registry can have a port. */
        private fun split(name: String): Pair<String, String> {
            val at = name.lastIndexOf(':')
            return if (at < 0 || '/' in name.substring(at)) name to "latest" else name.substring(0, at) to name.substring(at + 1)
        }

        fun of(id: String, typed: String, images: List<DockerImage>): ImportEffect {
            if (typed.isBlank()) return Nothing
            val name = split(typed.trim())
            val owner = images.find { image -> image.names.any { split(it) == name } }
            if (owner != null) {
                return if (owner.id == id) Known else if (owner.usedBy.isEmpty()) Nothing else Replaces(owner.usedBy)
            }
            val others = images.filter { it.usedBy.isNotEmpty() }.flatMap { it.names }.filter { split(it).first == name.first }
            return if (others.isEmpty()) Nothing else Suggests(others.distinct())
        }
    }
}

@Serializable
data class ImageChoice(val id: String, val name: String)

@Serializable
data class ImageChoices(val images: List<ImageChoice>)

/** A Compose project that the user is about to add. */
@Serializable
data class ComposeDraft(val id: String, val name: String, val compose: String, val env: String)

@Serializable
data class HostAddressReport(val address: String)
