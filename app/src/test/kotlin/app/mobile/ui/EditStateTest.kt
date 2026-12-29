package app.mobile.ui

import app.mobile.core.ServerForm
import app.mobile.ui.servers.ComposeForm
import app.mobile.ui.servers.EditMode
import app.mobile.ui.servers.EditState
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class EditStateTest {
    @Test
    fun wrongFieldsAreSaidUntilTheyAreRight() {
        val form = EditState(showErrors = true)
        assertTrue(form.isWrong)
        assertFalse(form.copy(form = ServerForm(name = "Web", start = "run", port = "8080")).isWrong)
        assertTrue(form.copy(mode = EditMode.COMPOSE).isWrong)
        assertTrue(form.copy(mode = EditMode.GIT).isWrong)
        assertFalse(EditState().isWrong)
    }

    @Test
    fun onlyRealChangesAreAskedAbout() {
        assertFalse(EditState().isChanged)
        assertTrue(EditState(form = ServerForm(name = "x")).isChanged)
        assertTrue(EditState(compose = ComposeForm(compose = "services: {}")).isChanged)
        assertFalse(EditState(form = ServerForm(name = "x"), savedId = "x").isChanged)
        assertFalse(EditState(existing = true, text = "a", loaded = "a").isChanged)
        assertFalse(EditState(existing = true).isChanged) // not loaded yet
        assertTrue(EditState(existing = true, text = "b", loaded = "a").isChanged)
    }
}
