package app.mobile.agent

import app.mobile.core.Problem
import app.mobile.core.RestoreOffer
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.withContext
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ImageImporterTest {
    private val documents = FakeDocuments().apply {
        contents["image"] = "not compressed".toByteArray()
        contents["backup"] = "age-encryption.org/v1\n".toByteArray()
    }
    private val agent = FakeImports()

    private fun TestScope.importer() = ImageImporter(documents, agent, TestScope(StandardTestDispatcher(testScheduler)))

    @Test
    fun aBackupAsksForItsPasswordUntilItFits() = runTest {
        val importer = importer()
        agent.onRestore = { password ->
            if (password != "right") throw AgentRefused(403, Problem("wrong password"))
            RestoreOffer("token", id = "web", name = "Web")
        }
        importer.start("backup")
        advanceUntilIdle()
        assertTrue(importer.state.value.needsPassword)
        importer.unlock("wrong")
        advanceUntilIdle()
        assertTrue(importer.state.value.wrongPassword)
        importer.unlock("right")
        advanceUntilIdle()
        assertNotNull(importer.state.value.offer)
        assertFalse(importer.state.value.sending)
        importer.cancel()
        advanceUntilIdle()
        assertEquals(listOf("token"), agent.cancelled)
    }

    @Test
    fun aSecondFileIsNotTakenWhileOneIsSent() = runTest {
        val importer = importer()
        assertTrue(importer.start("image"))
        assertFalse(importer.start("backup"))
        advanceUntilIdle()
        assertEquals("image", importer.state.value.file)
        assertNull(importer.state.value.error)
    }

    @Test
    fun aCancelledImportDoesNotTouchTheNextOne() = runTest {
        val importer = importer()
        // Blocked in a way that cancelling does not end, like a slow read.
        val blocked = CompletableDeferred<Unit>()
        agent.onUpload = { withContext(NonCancellable) { blocked.await() } }
        importer.start("image")
        advanceUntilIdle()
        importer.cancel()
        assertTrue(importer.start("backup"))
        advanceUntilIdle()
        val next = importer.state.value
        blocked.complete(Unit)
        advanceUntilIdle()
        assertEquals(next, importer.state.value)
        assertEquals("backup", next.file)
    }
}
