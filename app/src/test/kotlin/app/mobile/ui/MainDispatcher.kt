package app.mobile.ui

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.setMain
import org.junit.rules.TestWatcher
import org.junit.runner.Description

/** View models run on the main thread, which a test does not have. `runTest` then uses the same virtual time. */
@OptIn(ExperimentalCoroutinesApi::class)
class MainDispatcher : TestWatcher() {
    override fun starting(description: Description) = Dispatchers.setMain(StandardTestDispatcher())
    override fun finished(description: Description) = Dispatchers.resetMain()
}
