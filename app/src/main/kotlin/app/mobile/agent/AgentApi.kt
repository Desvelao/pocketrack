package app.mobile.agent

import app.mobile.core.AgentStatus
import app.mobile.core.BackupGaps
import app.mobile.core.BundleContents
import app.mobile.core.CleanupRequest
import app.mobile.core.ComposeDraft
import app.mobile.core.DownloadRequest
import app.mobile.core.GitJob
import app.mobile.core.GitRequest
import app.mobile.core.ImageChoice
import app.mobile.core.ImagesView
import app.mobile.core.PushCode
import app.mobile.core.RestoreDecision
import app.mobile.core.RestoreOffer
import app.mobile.core.Server
import app.mobile.core.StorageView
import java.io.InputStream
import java.io.OutputStream

// The parts of [AgentClient] that others use, so that tests can stand in for the agent.

/** What [ImageImporter] needs. */
interface ImportApi {
    suspend fun upload(input: InputStream, onSent: (Long) -> Unit): ImagesView
    suspend fun restore(input: InputStream, password: String, onSent: (Long) -> Unit): RestoreOffer
    suspend fun confirmRestore(token: String, decision: RestoreDecision): Server
    suspend fun cancelRestore(token: String)
    suspend fun images(): ImagesView
    suspend fun confirmUpload(id: String, choices: List<ImageChoice>)
}

/** What [ServerExporter] needs. */
interface ExportApi {
    suspend fun backup(id: String, password: String, to: OutputStream, onBytes: (Long) -> Unit)
    suspend fun bundle(id: String, to: OutputStream, onBytes: (Long) -> Unit)
}

/** What the files editor needs. */
interface FilesApi {
    suspend fun files(id: String): List<String>
    suspend fun server(id: String): Server
    suspend fun file(id: String, path: String): String
    suspend fun saveFile(id: String, path: String, text: String)
    suspend fun deleteFile(id: String, path: String)
}

/** What adding and editing a server needs. */
interface EditApi {
    suspend fun server(id: String): Server
    suspend fun create(manifest: String): Server
    suspend fun update(id: String, manifest: String): Server
    suspend fun check(draft: ComposeDraft): Server
    suspend fun create(draft: ComposeDraft): Server
    suspend fun clone(request: GitRequest): GitJob
    suspend fun git(): GitJob
    suspend fun cancelGit()
}

/** What the storage screen needs. */
interface StorageApi {
    suspend fun storage(): StorageView
    suspend fun status(): AgentStatus
    suspend fun cleanUp(request: CleanupRequest)
    suspend fun images(): ImagesView
}

/** What the cards for backup, bundle and Git need. */
interface SaveApi {
    suspend fun update(id: String): GitJob
    suspend fun git(): GitJob
    suspend fun cancelGit()
    suspend fun backupGaps(id: String): BackupGaps
    suspend fun bundleContents(id: String): BundleContents
}

/** What the images screen needs. */
interface ImagesApi {
    suspend fun images(): ImagesView
    suspend fun servers(): List<Server>
    suspend fun installDocker(): ImagesView
    suspend fun confirmUpload(id: String, choices: List<ImageChoice>)
    suspend fun cancelUpload(id: String)
    suspend fun deleteImage(id: String)
    suspend fun rollBack(id: String)
    suspend fun restart(id: String): Server
    suspend fun download(request: DownloadRequest)
    suspend fun cancelDownload()
    suspend fun dismissJob()
    suspend fun forgetRegistry(host: String)
    suspend fun pushCode(): PushCode
    suspend fun endPushCode()
}

/** What the setup and its test need. */
interface SetupApi {
    suspend fun status(): AgentStatus
    suspend fun create(manifest: String): Server
    suspend fun start(id: String): Server
    suspend fun stop(id: String): Server
    suspend fun server(id: String): Server
    suspend fun servers(): List<Server>
    suspend fun delete(id: String)
    suspend fun logs(id: String, service: String? = null): String
}

/** What hosting needs. */
interface HostApi {
    suspend fun server(id: String): Server
    suspend fun start(id: String): Server
    suspend fun stop(id: String): Server
    suspend fun setHostAddress(address: String)
    suspend fun exposed(id: String): List<Int>
}
