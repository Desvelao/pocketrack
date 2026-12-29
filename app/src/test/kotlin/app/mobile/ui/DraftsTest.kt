package app.mobile.ui

import androidx.lifecycle.SavedStateHandle
import app.mobile.core.ServerForm
import app.mobile.ui.servers.ComposeForm
import app.mobile.ui.servers.EditMode
import app.mobile.ui.servers.EditState
import app.mobile.ui.servers.FilesState
import app.mobile.ui.servers.GitForm
import app.mobile.ui.servers.fileDraft
import app.mobile.ui.servers.keepEdit
import app.mobile.ui.servers.keepFile
import app.mobile.ui.servers.restoreEdit
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class DraftsTest {
    private val handle = SavedStateHandle()

    @Test
    fun whatWasTypedComesBack() {
        val typed = EditState(
            mode = EditMode.COMPOSE, text = "a: 1", form = ServerForm(name = "Web", udp = true),
            compose = ComposeForm("Demo", "services: {}"), git = GitForm("x", "https://example.org/x.git", "main"),
        )
        handle.keepEdit(typed)
        assertEquals(typed, handle.restoreEdit(EditState()))
    }

    @Test
    fun secretsAndVeryLongTextsAreNotKept() {
        handle.keepEdit(EditState(compose = ComposeForm("Demo", "services: {}", env = "PASSWORD=hunter22")))
        val back = handle.restoreEdit(EditState())
        assertEquals("", back.compose.env)
        assertEquals(true, back.lost)
        assertNull(handle.keys().find { (handle.get<Any>(it) as? String)?.contains("hunter22") == true })

        handle.keepFile(FilesState(open = "config/.env", text = "PASSWORD=new", saved = ""))
        val env = handle.fileDraft()!!
        assertNull(env.text)
        assertEquals(true, env.lost)

        handle.keepFile(FilesState(open = "a.txt", text = "x".repeat(200_000), saved = ""))
        assertNull(handle.fileDraft()!!.text)
        handle.keepFile(FilesState(open = "a.txt", text = "new", saved = "old"))
        assertEquals("new", handle.fileDraft()!!.text)
        handle.keepFile(FilesState())
        assertNull(handle.fileDraft())
    }
}
