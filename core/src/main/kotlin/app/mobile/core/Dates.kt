package app.mobile.core

import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.DateTimeParseException
import java.time.format.FormatStyle
import java.util.Locale

/** The day of an instant of the agent, as people in [locale] write it, where the clock is in [zone]. */
fun dayOf(instant: String, zone: ZoneId, locale: Locale): String = try {
    DateTimeFormatter.ofLocalizedDate(FormatStyle.MEDIUM).withLocale(locale).withZone(zone).format(Instant.parse(instant))
} catch (_: DateTimeParseException) {
    instant.take(10)
}
