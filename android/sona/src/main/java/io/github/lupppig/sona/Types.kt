package io.github.lupppig.sona

import android.media.AudioDeviceInfo

/**
 * An output device, by its type and address. Android gives a device a new
 * ID each time it connects; its type and address stay the same, so routes
 * are kept by these.
 */
data class Output(val type: Int, val address: String) {
    /** Whether device is this output. */
    fun matches(device: AudioDeviceInfo) = device.type == type && device.address == address

    companion object {
        fun of(device: AudioDeviceInfo) = Output(device.type, device.address)
    }
}

/**
 * What Sona does with an app's audio. Saved by package, so settings can
 * be chosen before the app plays, and applied to every player the app
 * creates.
 *
 * @property output where the app plays, or null for where Android sends it.
 * @property volume a volume slider's position, in [0, 1]. The app's players
 *   are set to its square, so half way sounds about half as loud (-12 dB).
 * @property muted silences the app without losing its volume.
 */
data class AppSettings(
    val output: Output? = null,
    val volume: Float = 1f,
    val muted: Boolean = false,
) {
    init {
        require(volume in 0f..1f) { "volume $volume is outside [0, 1]" }
    }

    /** Whether these settings change nothing. */
    val isDefault get() = output == null && volume == 1f && !muted
}

/**
 * An app that plays audio, or is likely to.
 *
 * @property playing whether one of its players is playing now.
 * @property playingOn the ID of the device it plays on now, if playing.
 */
data class App(
    val packageName: String,
    val label: String,
    val uid: Int,
    val playing: Boolean,
    val playingOn: Int?,
    val settings: AppSettings,
)

/** Something Sona couldn't do. */
open class SonaException(message: String, cause: Throwable? = null) : Exception(message, cause)

/**
 * The helper isn't running: the phone restarted since it was started, or
 * it was never started. Start it with [SonaRouter.helperCommand].
 */
class HelperNotRunningException(cause: Throwable? = null) :
    SonaException("Sona's helper isn't running", cause)
