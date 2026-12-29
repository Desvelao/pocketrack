package app.mobile.ui.servers

import app.mobile.agent.AgentRefused
import app.mobile.core.GitJob
import java.io.IOException
import kotlinx.coroutines.delay

private const val PATIENCE = 10

/**
 * Follows a Git task of the agent until it ends, and gives each step to [show]. A few questions may stay unanswered, as
 * while the agent starts again. After too many the task counts as failed, so that it can be tried again.
 */
suspend fun followGit(first: GitJob, poll: suspend () -> GitJob, show: (GitJob) -> Unit): GitJob {
    var job = first
    var failures = 0
    show(job)
    while (job.isRunning) {
        delay(700)
        try {
            job = poll()
            failures = 0
        } catch (e: IOException) {
            if (++failures < PATIENCE) continue
            job = job.copy(state = "failed", error = (e as? AgentRefused)?.problem?.error.orEmpty())
        }
        show(job)
    }
    return job
}
