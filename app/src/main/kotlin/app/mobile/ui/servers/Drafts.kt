package app.mobile.ui.servers

import androidx.lifecycle.SavedStateHandle
import app.mobile.core.ServerForm

/**
 * What the user typed is kept in the saved state, for when Android ends the app. That is small and not for secrets: it
 * takes neither very long texts nor `.env` files.
 */
internal const val DRAFT_LIMIT = 100_000

internal fun isEnvFile(path: String) = path.substringAfterLast('/').let { it.endsWith(".env") || it.startsWith(".env.") }

private fun SavedStateHandle.text(key: String) = get<String>("draft.$key").orEmpty()

internal fun SavedStateHandle.keepEdit(state: EditState) {
    var lost = state.compose.env.isNotEmpty()
    fun keep(key: String, text: String) {
        set("draft.$key", text.takeIf { it.length <= DRAFT_LIMIT })
        if (text.length > DRAFT_LIMIT) lost = true
    }
    set("draft.mode", state.mode.name)
    keep("text", state.text)
    state.loaded?.let { keep("loaded", it) }
    val form = state.form
    set(
        "draft.form",
        arrayListOf(form.name, form.start, form.port, form.folder, form.install, form.health, form.distro, form.udp.toString()),
    )
    keep("composeName", state.compose.name)
    keep("compose", state.compose.compose)
    set("draft.git", arrayListOf(state.git.name, state.git.url, state.git.branch))
    set("draft.lost", lost)
}

/** [start] with what was typed before Android ended the app, or [start] itself. */
internal fun SavedStateHandle.restoreEdit(start: EditState): EditState {
    val mode = get<String>("draft.mode") ?: return start
    val form = get<ArrayList<String>>("draft.form")
    val git = get<ArrayList<String>>("draft.git")
    return start.copy(
        mode = EditMode.valueOf(mode),
        text = text("text"),
        // A very long one was not kept: it is asked for again.
        loaded = get<String>("draft.loaded")?.takeIf { get<String>("draft.text") != null },
        form = form?.let { ServerForm(it[0], it[1], it[2], it[3], it[4], it[5], it[6], it[7].toBoolean()) } ?: start.form,
        compose = ComposeForm(text("composeName"), text("compose")),
        git = git?.let { GitForm(it[0], it[1], it[2]) } ?: start.git,
        lost = get<Boolean>("draft.lost") == true,
    )
}

internal fun SavedStateHandle.keepFile(state: FilesState) {
    val open = state.open
    val kept = open != null && !isEnvFile(open) && state.text.length <= DRAFT_LIMIT && state.saved.length <= DRAFT_LIMIT
    set("draft.open", open)
    set("draft.text", state.text.takeIf { kept })
    set("draft.saved", state.saved.takeIf { kept })
    set("draft.lost", !kept && state.isChanged)
}

/** The file that was open. Its texts are null if they were not kept, and then it has to be read again. */
internal class FileDraft(val open: String, val text: String?, val saved: String?, val lost: Boolean)

internal fun SavedStateHandle.fileDraft(): FileDraft? = get<String>("draft.open")?.let {
    FileDraft(it, get("draft.text"), get("draft.saved"), get<Boolean>("draft.lost") == true)
}
