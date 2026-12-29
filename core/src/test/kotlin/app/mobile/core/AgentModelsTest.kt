package app.mobile.core

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertTrue

class AgentModelsTest {
    @Test
    fun readsAnAnswerOfTheAgent() {
        val server = AgentJson.decodeFromString<Server>(
            """{"id":"web","name":"Web","runtime":"native","port":8080,"state":"running",
                "startedAt":"2026-12-26T15:00:00Z","restarts":1,"issues":[{"level":"warning","code":"no_health",
                "message":"m"}],"new":1}""",
        )
        assertEquals(ServerState.RUNNING, server.state)
        assertFalse(server.issues.single().isBlocking)
    }

    @Test
    fun aStateOfANewerAgentIsUnknown() {
        val state = AgentJson.decodeFromString<Server>("""{"id":"a","name":"a","state":"dreaming"}""").state
        assertEquals(ServerState.UNKNOWN, state)
        assertFalse(state.isOn || state.canStart)
    }

    @Test
    fun aServerIsNeverBothOnAndStartable() {
        assertTrue(ServerState.entries.none { it.isOn && it.canStart })
    }

    @Test
    fun readsAComposeProjectAndImages() {
        val server = AgentJson.decodeFromString<Server>(
            """{"id":"demo","name":"Demo","runtime":"compose","port":8080,"state":"starting","restarts":0,"issues":[
                {"level":"blocked","code":"image_missing","message":"m"}],"tls":true,"services":[
                {"name":"db","state":"waiting","image":"db:1","missing":true,"port":5432,"restarts":0}]}""",
        )
        assertTrue(server.isCompose && server.tls && server.services.single().missing)
        assertEquals(ServerState.WAITING, server.services.single().state)
        val view = AgentJson.decodeFromString<ImagesView>(
            """{"ready":true,"images":[],"upload":{"id":"u","images":[{"id":"i","names":[],"arch":"arm64","os":"linux",
                "size":5,"fits":true}]},"job":{"kind":"import","state":"failed","error":"e"}}""",
        )
        assertTrue(view.job!!.hasFailed && view.upload!!.images.single().fits)
    }
}
