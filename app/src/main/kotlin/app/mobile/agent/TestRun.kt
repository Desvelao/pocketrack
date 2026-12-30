package app.mobile.agent

import app.mobile.core.ServerState
import app.mobile.core.TestServer
import java.io.IOException
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext

/** Starts a small server, waits until it answers and removes it again. Null if it answered, else what went wrong. */
suspend fun SetupApi.testRun(): Failure? = try {
    removeTest() // from a test that was interrupted
    create(TestServer.MANIFEST)
    start(TestServer.ID)
    // The agent only says "running" after the server answered over the network.
    var running = false
    for (i in 1..40) {
        running = server(TestServer.ID).state == ServerState.RUNNING
        if (running) break
        delay(500)
    }
    if (running) null else Failure(reason = logs(TestServer.ID).takeLast(300))
} catch (e: IOException) {
    e.failure()
} finally {
    withContext(NonCancellable) { runCatching { removeTest() } }
}

private suspend fun SetupApi.removeTest() {
    if (servers().none { it.id == TestServer.ID }) return
    stop(TestServer.ID)
    repeat(50) {
        if (server(TestServer.ID).state.canEdit) return delete(TestServer.ID)
        delay(300)
    }
}
