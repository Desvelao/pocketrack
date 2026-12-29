package app.mobile.core

import app.mobile.core.PhoneHealth.Warning
import java.io.ByteArrayOutputStream
import java.util.zip.GZIPOutputStream
import kotlin.random.Random
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertTrue

class TransfersTest {
    private fun gzip(first: String) = ByteArrayOutputStream().also { out ->
        GZIPOutputStream(out).use { it.write(first.toByteArray().copyOf(512)); it.write(Random(1).nextBytes(100_000)) }
    }.toByteArray()

    @Test
    fun tellsFilesApart() {
        assertEquals(FileKind.BACKUP, FileKind.of("age-encryption.org/v1\n-> scrypt".toByteArray()))
        assertEquals(FileKind.BUNDLE, FileKind.of(gzip("bundle.json").copyOf(FileKind.START)))
        assertEquals(FileKind.IMAGE, FileKind.of(gzip("bundle.json.txt").copyOf(FileKind.START)))
        assertEquals(FileKind.IMAGE, FileKind.of(gzip("manifest.json")))
        listOf("", "\u001f", "age", "blobs/").forEach { assertEquals(FileKind.IMAGE, FileKind.of(it.toByteArray())) }
        assertEquals(FileKind.IMAGE, FileKind.of(byteArrayOf(0x1f, 0x8b.toByte(), 1, 2, 3)))
    }

    @Test
    fun warnsWhenThePhoneIsInTrouble() {
        assertEquals(emptyList(), PhoneHealth().warnings)
        assertEquals(emptyList(), PhoneHealth(battery = 10, charging = true, temperature = 42.9).warnings)
        assertEquals(Warning.entries.toList(), PhoneHealth(20, false, 43.0, lowMemory = true).warnings)
    }

    @Test
    fun readsTheAnswersOfTheAgent() {
        val offer = AgentJson.decodeFromString<RestoreOffer>(
            """{"token":"t","kind":"bundle","id":"a","name":"A","runtime":"compose","created":"2026-12-28T15:00:00Z","size":1,
                "exists":true,"ask":["KEY"],"images":["g:1"],"upload":"u"}""",
        )
        assertTrue(offer.isBundle && offer.exists)
        val storage = AgentJson.decodeFromString<StorageView>(
            """{"servers":[{"id":"a","name":"A","containers":1,"files":2,"logs":3}],"images":[{"id":"i","names":[],"was":["g:1"],
                "arch":"arm64","size":5,"imported":"2026-12-28T15:00:00Z"}],"containers":[{"name":"x","size":4}]}""",
        )
        assertEquals(listOf("g:1"), storage.images.single().was)
        val server = AgentJson.decodeFromString<Server>(
            """{"id":"a","name":"A","runtime":"compose","state":"running","cpu":12.5,"memory":9,"source":{"url":"https://x/y"},
                "services":[{"name":"g","state":"running","outdated":true}]}""",
        )
        assertTrue(server.isOutdated && server.source != null && server.cpu == 12.5)
        assertFalse(GitRequest("a", "A", "http://x/yyyyyyy").isComplete)
        assertTrue(GitRequest("a", "A", "https://x/y").isComplete)
    }

    @Test
    fun everyExampleIsComplete() {
        Example.entries.forEach { assertEquals(emptySet(), it.form.errors(), it.name) }
        assertTrue("runtime: distro\ndistro: \"debian:stable\"\n" in Example.DEBIAN.form.toManifest())
        val ports = Example.entries.map { it.form.port }
        assertEquals(ports.distinct(), ports)
    }

    @Test
    fun aDistributionNeedsTheNameOfAnImage() {
        val form = Example.DEBIAN.form
        listOf("debian", "ubuntu:24.04", "ghcr.io/a/b:c").forEach { assertEquals(emptySet(), form.copy(distro = it).errors()) }
        listOf(" ", "--help", "a b", "Debian", "x;y").forEach { assertEquals(setOf(ServerForm.Field.DISTRO), form.copy(distro = it).errors()) }
    }

    @Test
    fun `null lists are empty`() {
        val contents = AgentJson.decodeFromString<BundleContents>("""{"files":null,"hidden":null,"leaks":null,"images":null}""")
        assertEquals(BundleContents(), contents)
    }
}
