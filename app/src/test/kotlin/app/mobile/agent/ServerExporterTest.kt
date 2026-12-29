package app.mobile.agent

import app.mobile.R
import java.io.IOException
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Test

class ServerExporterTest {
    private val documents = FakeDocuments()
    private val agent = FakeExports()

    private fun TestScope.exporter() = ServerExporter(documents, agent, TestScope(StandardTestDispatcher(testScheduler)))

    @Test
    fun aCompleteFileStays() = runTest {
        val exporter = exporter()
        agent.work = { it.write(1) }
        exporter.bundle("web", "file")
        advanceUntilIdle()
        assertEquals(ExportState("web"), exporter.state.value)
        assertEquals(emptyList<String>(), documents.deleted)
    }

    @Test
    fun aFailedFileIsDeleted() = runTest {
        val exporter = exporter()
        agent.work = { throw IOException("gone") }
        exporter.backup("web", "password", "file")
        advanceUntilIdle()
        assertEquals(Failure(R.string.error_export), exporter.state.value.error)
        assertEquals(listOf("file"), documents.deleted)
    }

    @Test
    fun aCancelledFileIsDeleted() = runTest {
        val exporter = exporter()
        agent.work = { awaitCancellation() }
        exporter.bundle("web", "file")
        advanceUntilIdle()
        exporter.cancel()
        assertEquals(ExportState(), exporter.state.value)
        advanceUntilIdle()
        assertEquals(listOf("file"), documents.deleted)
    }
}
