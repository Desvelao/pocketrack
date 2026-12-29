package app.mobile.agent

import app.mobile.core.ImageChoice
import app.mobile.core.ImagesView
import app.mobile.core.RestoreDecision
import app.mobile.core.RestoreOffer
import app.mobile.core.Server
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream

class FakeDocuments : Documents {
    val contents = mutableMapOf<String, ByteArray>()
    val written = mutableMapOf<String, ByteArrayOutputStream>()
    val deleted = mutableListOf<String>()

    override fun describe(file: String) = file to (contents[file]?.size?.toLong() ?: 0L)
    override fun read(file: String): InputStream = contents[file]?.inputStream() ?: throw IOException("the file cannot be opened")
    override fun write(file: String): OutputStream = ByteArrayOutputStream().also { written[file] = it }
    override fun delete(file: String) { deleted += file }
}

/** Every call does what the test put there. */
class FakeImports : ImportApi {
    var onUpload: suspend () -> Unit = {}
    var onRestore: suspend (String) -> RestoreOffer = { RestoreOffer("token", id = "web", name = "Web") }
    val cancelled = mutableListOf<String>()

    override suspend fun upload(input: InputStream, onSent: (Long) -> Unit): ImagesView {
        onUpload()
        onSent(input.readBytes().size.toLong())
        return ImagesView()
    }

    override suspend fun restore(input: InputStream, password: String, onSent: (Long) -> Unit) = onRestore(password)
    override suspend fun confirmRestore(token: String, decision: RestoreDecision) = Server(decision.id, decision.name)
    override suspend fun cancelRestore(token: String) { cancelled += token }
    override suspend fun images() = ImagesView()
    override suspend fun confirmUpload(id: String, choices: List<ImageChoice>) {}
}

class FakeExports(var work: suspend (OutputStream) -> Unit = {}) : ExportApi {
    override suspend fun backup(id: String, password: String, to: OutputStream, onBytes: (Long) -> Unit) = work(to)
    override suspend fun bundle(id: String, to: OutputStream, onBytes: (Long) -> Unit) = work(to)
}
