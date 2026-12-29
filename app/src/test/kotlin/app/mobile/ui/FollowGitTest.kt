package app.mobile.ui

import app.mobile.core.GitJob
import app.mobile.ui.servers.followGit
import java.io.IOException
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Test

class FollowGitTest {
    private val running = GitJob("web", "running")

    @Test
    fun aFewQuestionsMayStayUnanswered() = runTest {
        var asked = 0
        val end = followGit(running, { if (++asked < 10) throw IOException("gone") else GitJob("web", "done") }) {}
        assertEquals("done", end.state)
    }

    @Test
    fun anAgentThatStaysSilentFailsTheTask() = runTest {
        val shown = mutableListOf<GitJob>()
        val end = followGit(running, { throw IOException("gone") }, shown::add)
        assertEquals(running.copy(state = "failed", error = ""), end)
        assertEquals(listOf(running, end), shown)
    }
}
