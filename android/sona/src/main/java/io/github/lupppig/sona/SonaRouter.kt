package io.github.lupppig.sona

import android.content.Context
import android.content.Intent
import android.content.pm.ApplicationInfo
import android.media.AudioDeviceCallback
import android.media.AudioDeviceInfo
import android.media.AudioManager
import android.media.AudioPlaybackConfiguration
import android.os.Handler
import android.os.Looper
import java.util.concurrent.CopyOnWriteArraySet

/**
 * Routes other apps to output devices and sets their volume and mute, as
 * Sona's `wasapi.Router` does on Windows.
 *
 * Android lets only system apps do this. Sona does it through a helper
 * built into your app, which runs as the shell user (Android 13+). Start
 * it after each reboot by running [helperCommand] in `adb shell`.
 *
 * Settings are saved by package, so they can be set for apps that aren't
 * playing yet, and outlive the helper: they are sent to it whenever they
 * change and whenever it starts, and it applies them to every player an
 * app creates.
 *
 * Methods that talk to the helper block for up to a few seconds: call
 * them off the main thread. Listeners are added and removed on the main
 * thread and called there.
 */
class SonaRouter(context: Context) {
    private val context = context.applicationContext
    private val store = Store(this.context)

    /**
     * The shell command that starts the helper from this app's APK, to run
     * in `adb shell`. It returns at once and leaves the helper running.
     */
    val helperCommand: String
        get() {
            val pkg = context.packageName
            return "CLASSPATH=\$(pm path $pkg | head -n 1 | cut -d: -f2) " +
                "setsid nohup app_process /system/bin $HELPER_MAIN $pkg </dev/null >/dev/null 2>&1 &"
        }

    /** Whether the helper is running and answering. Blocks. */
    fun isHelperRunning(): Boolean = try {
        HelperClient.call(context, Protocol.request("hello"))
        true
    } catch (_: HelperNotRunningException) {
        false
    }

    /** The output devices apps can be routed to, connected now. */
    fun outputs(): List<AudioDeviceInfo> =
        context.getSystemService(AudioManager::class.java)
            .getDevices(AudioManager.GET_DEVICES_OUTPUTS)
            .filter { it.isSink && it.type in ROUTABLE }

    /**
     * The apps playing now, then apps likely to play: media players, apps
     * in the audio, video and game categories, apps seen playing before
     * and apps with settings. Only apps the user can open are listed, and
     * not this app. Blocks.
     *
     * @throws HelperNotRunningException without the helper, which alone
     *   can see which app each player belongs to.
     */
    fun apps(): List<App> {
        val players = HelperClient.call(context, Protocol.request("players")).getJSONArray("players")
        val pm = context.packageManager
        val listable = AudioApps.find(context, store)
        val settings = store.settings()

        val playingOn = linkedMapOf<String, Int>()
        for (i in 0 until players.length()) {
            val p = players.getJSONObject(i)
            if (p.getInt("state") != Protocol.PLAYER_STARTED) continue
            // Any app the user can open, not only those found likely to play.
            val pkg = pm.getPackagesForUid(p.getInt("uid"))
                ?.firstOrNull { it != context.packageName && pm.getLaunchIntentForPackage(it) != null }
                ?: continue
            playingOn.putIfAbsent(pkg, p.getInt("deviceId"))
            store.sawPlaying(pkg)
        }
        fun app(pkg: String) = App(
            packageName = pkg,
            label = AudioApps.label(context, pkg),
            uid = pm.getApplicationInfo(pkg, 0).uid,
            playing = pkg in playingOn,
            playingOn = playingOn[pkg],
            settings = settings[pkg] ?: AppSettings(),
        )
        return playingOn.keys.map(::app) +
            listable.filter { it !in playingOn }.map(::app).sortedBy { it.label.lowercase() }
    }

    /** pkg's settings, the defaults if it has none. */
    fun settings(pkg: String): AppSettings = store.settings()[pkg] ?: AppSettings()

    /** Plays pkg on device, or where Android sends it for null. Blocks. */
    fun setOutput(pkg: String, device: AudioDeviceInfo?) =
        update(pkg) { it.copy(output = device?.let(Output::of)) }

    /** Sets pkg's volume, a slider position in [0, 1] (see [AppSettings.volume]). Blocks. */
    fun setVolume(pkg: String, volume: Float) = update(pkg) { it.copy(volume = volume) }

    fun setMuted(pkg: String, muted: Boolean) = update(pkg) { it.copy(muted = muted) }

    /** Gives pkg back to Android: its own output, full volume, unmuted. Blocks. */
    fun reset(pkg: String) = update(pkg) { AppSettings() }

    /**
     * Whether apps play together. Android pauses an app when another
     * starts playing, which is wrong when they play on different devices.
     * When this is on, media apps keep playing; calls, ringtones, alarms
     * and the assistant still pause them until they end. Setting it blocks.
     */
    var appsPlayTogether: Boolean
        get() = store.playTogether
        set(on) {
            store.playTogether = on
            HelperClient.push(context)
        }

    private fun update(pkg: String, change: (AppSettings) -> AppSettings) {
        store.update(pkg, change)
        HelperClient.push(context)
    }

    /**
     * Calls listener on the main thread after outputs connect or
     * disconnect, an app starts or stops playing, or the helper starts. A
     * burst of changes calls it once.
     */
    fun addListener(listener: Runnable) = Changes.add(context, listener)

    fun removeListener(listener: Runnable) = Changes.remove(context, listener)

    private companion object {
        const val HELPER_MAIN = "io.github.lupppig.sona.helper.HelperMain"

        /** Devices that play an app's media: not call, echo or virtual ones. */
        val ROUTABLE = setOf(
            AudioDeviceInfo.TYPE_BUILTIN_EARPIECE,
            AudioDeviceInfo.TYPE_BUILTIN_SPEAKER,
            AudioDeviceInfo.TYPE_WIRED_HEADSET,
            AudioDeviceInfo.TYPE_WIRED_HEADPHONES,
            AudioDeviceInfo.TYPE_LINE_ANALOG,
            AudioDeviceInfo.TYPE_LINE_DIGITAL,
            AudioDeviceInfo.TYPE_AUX_LINE,
            AudioDeviceInfo.TYPE_BLUETOOTH_A2DP,
            AudioDeviceInfo.TYPE_BLE_HEADSET,
            AudioDeviceInfo.TYPE_BLE_SPEAKER,
            AudioDeviceInfo.TYPE_HEARING_AID,
            AudioDeviceInfo.TYPE_USB_DEVICE,
            AudioDeviceInfo.TYPE_USB_HEADSET,
            AudioDeviceInfo.TYPE_USB_ACCESSORY,
            AudioDeviceInfo.TYPE_HDMI,
            AudioDeviceInfo.TYPE_DOCK,
        )
    }
}

/** Apps likely to play audio. */
internal object AudioApps {
    fun find(context: Context, store: Store): Set<String> {
        val pm = context.packageManager
        val launchable = pm.queryIntentActivities(
            Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER), 0,
        ).map { it.activityInfo.packageName }.toSet()
        val found = linkedSetOf<String>()
        // Media players offer a MediaBrowserService, for headphone controls
        // and Android Auto.
        for (r in pm.queryIntentServices(Intent("android.media.browse.MediaBrowserService"), 0)) {
            found += r.serviceInfo.packageName
        }
        for (pkg in launchable) {
            val category = pm.getApplicationInfo(pkg, 0).category
            if (category == ApplicationInfo.CATEGORY_AUDIO ||
                category == ApplicationInfo.CATEGORY_VIDEO ||
                category == ApplicationInfo.CATEGORY_GAME
            ) found += pkg
        }
        found += store.seen()
        found += store.settings().keys
        return found.filterTo(linkedSetOf()) { it != context.packageName && it in launchable }
    }

    fun label(context: Context, pkg: String): String = try {
        val pm = context.packageManager
        pm.getApplicationLabel(pm.getApplicationInfo(pkg, 0)).toString()
    } catch (_: Exception) {
        pkg
    }
}

/**
 * Tells listeners when outputs or playback change, or the helper starts.
 * Playback events reach apps anonymised, which is enough to know when to
 * look again.
 */
internal object Changes {
    private val main = Handler(Looper.getMainLooper())
    private val listeners = CopyOnWriteArraySet<Runnable>()
    private val fire = Runnable { for (l in listeners) l.run() }

    private val devices = object : AudioDeviceCallback() {
        override fun onAudioDevicesAdded(added: Array<out AudioDeviceInfo>) = soon()
        override fun onAudioDevicesRemoved(removed: Array<out AudioDeviceInfo>) = soon()
    }
    private val playback = object : AudioManager.AudioPlaybackCallback() {
        override fun onPlaybackConfigChanged(configs: MutableList<AudioPlaybackConfiguration>) = soon()
    }

    fun soon() {
        main.removeCallbacks(fire)
        main.postDelayed(fire, 400)
    }

    fun add(context: Context, l: Runnable) {
        check(Looper.myLooper() == Looper.getMainLooper()) { "add listeners on the main thread" }
        if (listeners.isEmpty()) {
            val am = context.getSystemService(AudioManager::class.java)
            am.registerAudioDeviceCallback(devices, main)
            am.registerAudioPlaybackCallback(playback, main)
        }
        listeners += l
    }

    fun remove(context: Context, l: Runnable) {
        check(Looper.myLooper() == Looper.getMainLooper()) { "remove listeners on the main thread" }
        if (listeners.remove(l) && listeners.isEmpty()) {
            main.removeCallbacks(fire)
            val am = context.getSystemService(AudioManager::class.java)
            am.unregisterAudioDeviceCallback(devices)
            am.unregisterAudioPlaybackCallback(playback)
        }
    }
}
