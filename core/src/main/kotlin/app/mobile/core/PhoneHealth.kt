package app.mobile.core

/** How the phone is doing. Android does not tell apps how busy the whole processor is. */
data class PhoneHealth(
    /** 0 to 100, or null if it is not known. */
    val battery: Int? = null,
    val charging: Boolean = false,
    /** Of the battery, in degrees Celsius. */
    val temperature: Double? = null,
    val freeMemory: Long = 0,
    /** Android has started to close apps. */
    val lowMemory: Boolean = false,
) {
    enum class Warning { HOT, LOW_BATTERY, LOW_MEMORY }

    /** The most urgent one first. */
    val warnings: List<Warning> get() = buildList {
        if (temperature != null && temperature >= HOT) add(Warning.HOT)
        if (battery != null && battery <= LOW && !charging) add(Warning.LOW_BATTERY)
        if (lowMemory) add(Warning.LOW_MEMORY)
    }

    companion object {
        /** Phones slow down and stop charging at about this temperature of the battery. */
        const val HOT = 43.0
        const val LOW = 20
    }
}
