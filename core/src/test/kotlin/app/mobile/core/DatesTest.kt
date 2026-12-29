package app.mobile.core

import java.time.ZoneId
import java.util.Locale
import org.junit.Assert.assertEquals
import org.junit.Test

class DatesTest {
    @Test
    fun theDayIsThatOfTheUser() {
        val made = "2026-12-28T23:30:00.123456789Z"
        assertEquals("Dec 29, 2026", dayOf(made, ZoneId.of("Europe/Madrid"), Locale.US))
        assertEquals("Dec 28, 2026", dayOf(made, ZoneId.of("UTC"), Locale.US))
        assertEquals("", dayOf("", ZoneId.of("UTC"), Locale.US))
    }
}
