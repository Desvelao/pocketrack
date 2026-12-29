package app.mobile.core

import app.mobile.core.ImportEffect.Companion.of
import app.mobile.core.ImportEffect.Known
import app.mobile.core.ImportEffect.Nothing
import app.mobile.core.ImportEffect.Replaces
import app.mobile.core.ImportEffect.Suggests
import kotlin.test.Test
import kotlin.test.assertEquals

class ImportEffectTest {
    private val used = DockerImage("a", listOf("demo:1"), usedBy = listOf("Demo"))

    @Test
    fun saysWhatTheImportDoes() {
        val images = listOf(used, DockerImage("old", was = listOf("demo:1")), DockerImage("c", listOf("free:1")))
        assertEquals(Known, of("a", " demo:1 ", images))
        assertEquals(Replaces(listOf("Demo")), of("b", "demo:1", images))
        assertEquals(Replaces(listOf("Demo")), of("old", "demo:1", images)) // goes back to it
        assertEquals(Suggests(listOf("demo:1")), of("b", "demo:2", images))
        assertEquals(Suggests(listOf("demo:1")), of("b", "demo", images))
        listOf("", "other/demo:1", "demo-2:1", "free:1", "free:2").forEach { assertEquals(Nothing, of("b", it, images), it) }
    }

    @Test
    fun understandsNames() {
        val images = listOf(DockerImage("a", listOf("web:latest"), usedBy = listOf("G")), DockerImage("b", listOf("host:5000/web:1"), usedBy = listOf("H")))
        assertEquals(Known, of("a", "web", images))
        assertEquals(Suggests(listOf("host:5000/web:1")), of("x", "host:5000/web", images))
        assertEquals(Nothing, of("x", "host:5001/web:1", images))
    }
}
