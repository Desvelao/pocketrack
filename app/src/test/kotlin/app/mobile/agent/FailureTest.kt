package app.mobile.agent

import app.mobile.R
import app.mobile.core.Problem
import java.io.IOException
import org.junit.Assert.assertEquals
import org.junit.Test

class FailureTest {
    @Test
    fun onlyTheWordsOfTheAgentArePassedOn() {
        assertEquals(Failure(reason = "it is busy"), AgentRefused(409, Problem("it is busy")).failure())
        assertEquals(Failure(R.string.error_agent), IOException("Failed to connect to /127.0.0.1:7070").failure())
        assertEquals(Failure(R.string.error_agent), IOException().failure())
        assertEquals(Failure(R.string.error_termux_failed, "code 1"), AppFailure(R.string.error_termux_failed, "code 1").failure())
    }
}
