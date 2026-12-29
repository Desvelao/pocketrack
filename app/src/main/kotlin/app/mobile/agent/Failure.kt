package app.mobile.agent

import androidx.annotation.StringRes
import app.mobile.R
import java.io.IOException

/** Something that this app found wrong, with a text of its own. [detail] fills the place in it. */
open class AppFailure(@StringRes val text: Int, val detail: String? = null) : IOException(detail)

/** What to tell the user: the words of the agent, or a text of the app with [detail] in it. Never nothing. */
data class Failure(@StringRes val text: Int = 0, val detail: String = "", val reason: String = "")

/** Nothing came back from the agent, unlike a refusal or something that the app found itself. */
val IOException.isNoAnswer get() = this !is AgentRefused && this !is AppFailure

/**
 * The only place that turns an exception into words for the user. [fallback] is said for errors of the system, whose own
 * texts such as "Failed to connect to /127.0.0.1:7070" mean nothing to most people.
 */
fun IOException.failure(@StringRes fallback: Int = R.string.error_agent): Failure = when {
    this is AgentRefused && problem.error.isNotBlank() -> Failure(reason = problem.error)
    this is AppFailure -> Failure(text, detail.orEmpty())
    else -> Failure(fallback)
}
