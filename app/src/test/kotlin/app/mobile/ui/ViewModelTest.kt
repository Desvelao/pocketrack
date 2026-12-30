package app.mobile.ui

import androidx.lifecycle.SavedStateHandle
import app.mobile.R
import app.mobile.agent.AgentRefused
import app.mobile.agent.EditApi
import app.mobile.agent.ExportState
import app.mobile.agent.Exporter
import app.mobile.agent.Failure
import app.mobile.agent.FilesApi
import app.mobile.agent.ImagesApi
import app.mobile.agent.ImportState
import app.mobile.agent.Importer
import app.mobile.agent.Installer
import app.mobile.agent.SaveApi
import app.mobile.agent.SetupApi
import app.mobile.agent.StorageApi
import app.mobile.core.AgentStatus
import app.mobile.core.BackupGaps
import app.mobile.core.BundleContents
import app.mobile.core.CleanupRequest
import app.mobile.core.ComposeDraft
import app.mobile.core.DownloadRequest
import app.mobile.core.GitJob
import app.mobile.core.GitRequest
import app.mobile.core.ImageChoice
import app.mobile.core.ImageJob
import app.mobile.core.ImagesView
import app.mobile.core.Issue
import app.mobile.core.Problem
import app.mobile.core.PushCode
import app.mobile.core.RestoreDecision
import app.mobile.core.Server
import app.mobile.core.ServerState
import app.mobile.core.StorageView
import app.mobile.core.TestServer
import app.mobile.data.SetupSettings
import app.mobile.termux.TermuxApi
import app.mobile.termux.TermuxResult
import app.mobile.ui.images.DownloadForm
import app.mobile.ui.images.ImagesViewModel
import app.mobile.ui.servers.ComposeForm
import app.mobile.ui.servers.EditMode
import app.mobile.ui.servers.EditServerViewModel
import app.mobile.ui.servers.FilesViewModel
import app.mobile.ui.servers.SaveViewModel
import app.mobile.ui.settings.StorageViewModel
import app.mobile.ui.setup.SetupError
import app.mobile.ui.setup.SetupViewModel
import java.io.IOException
import java.time.Clock
import java.time.Instant
import java.time.ZoneOffset
import kotlin.time.Duration
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

private fun unused(): Nothing = error("not used by this test")

private class FakeImporter : Importer {
    override val state = MutableStateFlow(ImportState())
    override fun start(file: String) = true
    override fun unlock(password: String) {}
    override fun cancel() {}
    override suspend fun confirm(decision: RestoreDecision) = decision.id
}

private class FakeExporter : Exporter {
    val calls = mutableListOf<String>()
    override val state = MutableStateFlow(ExportState())
    override fun backup(id: String, password: String, to: String) { calls += "backup $password $to" }
    override fun bundle(id: String, to: String) { calls += "bundle $to" }
    override fun cancel() {}
    override fun dismiss() {}
    override fun discard(file: String) { calls += "discard $file" }
}

class ViewModelTest {
    @get:Rule val main = MainDispatcher()

    @Test
    fun aComposeProjectIsCheckedBeforeItIsSaved() = runTest {
        val calls = mutableListOf<String>()
        var fail = false
        val agent = object : EditApi {
            override suspend fun check(draft: ComposeDraft): Server {
                calls += "check"
                if (fail) throw IOException("Failed to connect")
                return Server(draft.id, draft.name)
            }
            override suspend fun create(draft: ComposeDraft) = Server(draft.id, draft.name).also { calls += "create" }
            override suspend fun server(id: String) = unused()
            override suspend fun create(manifest: String) = unused()
            override suspend fun update(id: String, manifest: String) = unused()
            override suspend fun clone(request: GitRequest) = unused()
            override suspend fun git() = unused()
            override suspend fun cancelGit() = unused()
        }
        val model = EditServerViewModel(SavedStateHandle(), agent, FakeImporter())
        model.setMode(EditMode.COMPOSE)
        model.setCompose(ComposeForm("Demo", "services: {}"))
        fail = true
        model.save()
        advanceUntilIdle()
        assertEquals(Failure(R.string.error_agent), model.state.value.error)
        assertNull(model.state.value.compose.checked)

        fail = false
        model.save()
        advanceUntilIdle()
        model.save()
        advanceUntilIdle()
        assertEquals(listOf("check", "check", "create"), calls)
        assertEquals("demo", model.state.value.savedId)
    }

    @Test
    fun aFileThatCannotBeSavedStaysOpen() = runTest {
        var refuse = true
        var text = "a: 1"
        val agent = object : FilesApi {
            override suspend fun files(id: String) = listOf("compose.yaml")
            override suspend fun server(id: String) = Server(id, "Demo", issues = emptyList<Issue>())
            override suspend fun file(id: String, path: String) = text
            override suspend fun saveFile(id: String, path: String, text: String) {
                if (refuse) throw AgentRefused(409, Problem("it is busy"))
            }
            override suspend fun deleteFile(id: String, path: String) = unused()
        }
        val model = FilesViewModel(SavedStateHandle(mapOf("id" to "demo")), agent)
        advanceUntilIdle()
        model.open("compose.yaml")
        advanceUntilIdle()
        model.edit("a: 2")
        model.save()
        advanceUntilIdle()
        assertEquals("compose.yaml", model.state.value.open)
        assertEquals("a: 2", model.state.value.text)
        assertEquals(Failure(reason = "it is busy"), model.state.value.error)
        refuse = false
        model.save()
        advanceUntilIdle()
        assertNull(model.state.value.open)
    }

    private class Setup : SetupApi {
        val calls = mutableListOf<String>()
        var there = false
        var broken = false

        override suspend fun status(): AgentStatus = unused()
        override suspend fun create(manifest: String) = Server(TestServer.ID, "Setup test").also { there = true; calls += "create" }
        override suspend fun start(id: String): Server {
            if (broken) throw IOException("gone")
            return Server(id, "Setup test")
        }
        override suspend fun stop(id: String) = Server(id, "Setup test").also { calls += "stop" }
        override suspend fun server(id: String) = Server(id, "Setup test", state = ServerState.STOPPED)
        override suspend fun servers() = if (there) listOf(Server(TestServer.ID, "Setup test")) else emptyList()
        override suspend fun delete(id: String) { there = false; calls += "delete" }
        override suspend fun logs(id: String, service: String?) = "the last lines"
    }

    private fun setup(agent: SetupApi) = SetupViewModel(
        object : TermuxApi {
            override val isInstalled = true
            override val isPermitted = true
            override val isBatteryUnrestricted = true
            override suspend fun run(script: String, timeout: Duration): TermuxResult? = null
        },
        object : Installer {
            override suspend fun install() = unused()
            override suspend fun statusOrNull(): AgentStatus? = null
            override suspend fun wake() = unused()
        },
        agent,
        object : SetupSettings {
            override val childProcessesConfirmed = flowOf(true)
            override val batterySkipped = flowOf(false)
            override suspend fun setSetupDone() = unused()
            override suspend fun setOff(off: Boolean) = unused()
            override suspend fun setChildProcessesConfirmed() = unused()
            override suspend fun setBatterySkipped() = unused()
        },
    )

    @Test
    fun aSetupTestThatFailsIsCleanedUp() = runTest {
        for (broken in listOf(true, false)) {
            val agent = Setup().also { it.broken = broken }
            val model = setup(agent)
            model.runTest()
            advanceUntilIdle()
            assertEquals(SetupError.TEST, model.state.value.error)
            assertEquals(if (broken) Failure(R.string.error_agent) else Failure(reason = "the last lines"), model.state.value.details)
            assertEquals(listOf("create", "stop", "delete"), agent.calls)
        }
    }

    private class Images : ImagesApi {
        var job: ImageJob? = null
        var expires = "2026-01-01T00:10:00Z"
        override suspend fun images() = ImagesView(ready = true, job = job)
        override suspend fun servers() = emptyList<Server>()
        override suspend fun pushCode() = PushCode("123456", expires)
        override suspend fun download(request: DownloadRequest) { job = ImageJob("download", "running") }
        override suspend fun installDocker() = unused()
        override suspend fun confirmUpload(id: String, choices: List<ImageChoice>) = unused()
        override suspend fun cancelUpload(id: String) = unused()
        override suspend fun deleteImage(id: String) = unused()
        override suspend fun rollBack(id: String) = unused()
        override suspend fun restart(id: String) = unused()
        override suspend fun cancelDownload() = unused()
        override suspend fun dismissJob() = unused()
        override suspend fun forgetRegistry(host: String) = unused()
        override suspend fun endPushCode() = unused()
    }

    @Test
    fun aPushCodeDisappearsWhenItExpires() = runTest {
        var now = Instant.parse("2026-01-01T00:00:00Z")
        val clock = object : Clock() {
            override fun instant() = now
            override fun getZone() = ZoneOffset.UTC
            override fun withZone(zone: java.time.ZoneId) = this
        }
        val model = ImagesViewModel(SavedStateHandle(), Images(), FakeImporter(), clock)
        backgroundScope.launch { model.state.collect {} }
        model.makeCode()
        advanceTimeBy(2_000)
        assertEquals("123456", model.state.value.code?.code)
        now = Instant.parse("2026-01-01T00:11:00Z")
        advanceTimeBy(2_000)
        assertNull(model.state.value.code)
    }

    @Test
    fun theDownloadFormStaysUntilTheImageHasArrived() = runTest {
        val agent = Images()
        val saved = SavedStateHandle()
        val model = ImagesViewModel(saved, agent, FakeImporter(), Clock.systemUTC())
        backgroundScope.launch { model.state.collect {} }
        model.setForm(DownloadForm("private/web:1", "me", "secret"))
        model.download(DownloadRequest("private/web:1", "me", "secret"))
        advanceTimeBy(2_000)
        agent.job = ImageJob("download", "failed", error = "wrong token")
        advanceTimeBy(2_000)
        assertEquals("secret", model.state.value.form?.token)
        assertTrue(saved.keys().none { saved.get<Any>(it) == "secret" })

        model.download(DownloadRequest("private/web:1", "me", "secret"))
        advanceTimeBy(2_000)
        agent.job = ImageJob("download", "done")
        advanceTimeBy(2_000)
        assertNull(model.state.value.form)
    }

    @Test
    fun aCleanUpThatFailsSaysSo() = runTest {
        var job: ImageJob? = null
        val agent = object : StorageApi {
            override suspend fun storage() = StorageView()
            override suspend fun status() = AgentStatus("1", diskFree = 5)
            override suspend fun cleanUp(request: CleanupRequest) { job = ImageJob("delete", "failed", error = "udocker could not delete it") }
            override suspend fun images() = ImagesView(job = job)
        }
        val model = StorageViewModel(agent)
        advanceUntilIdle()
        model.cleanUp(StorageView(images = listOf(app.mobile.core.DockerImage("a"))))
        advanceUntilIdle()
        assertEquals(Failure(R.string.error_cleanup, "udocker could not delete it"), model.state.value.error)
    }

    @Test
    fun theBackupPasswordOutlivesThePickerOrTheEmptyFileGoes() = runTest {
        val agent = object : SaveApi {
            override suspend fun update(id: String): GitJob = unused()
            override suspend fun git() = unused()
            override suspend fun cancelGit() = unused()
            override suspend fun backupGaps(id: String) = BackupGaps()
            override suspend fun bundleContents(id: String): BundleContents = unused()
        }
        val exporter = FakeExporter()
        val model = SaveViewModel(SavedStateHandle(mapOf("id" to "demo")), agent, exporter)
        model.askBackup()
        model.setPassword("long enough")
        model.backup(null) // the user left the picker
        assertEquals("long enough", model.state.value.password)
        model.backup("file")
        assertNull(model.state.value.password)
        // Android ended the app while the picker was open.
        val after = SaveViewModel(SavedStateHandle(mapOf("id" to "demo")), agent, exporter)
        after.backup("other")
        assertTrue(after.state.value.lost)
        assertEquals(listOf("backup long enough file", "discard other"), exporter.calls)
        advanceUntilIdle()
    }
}
