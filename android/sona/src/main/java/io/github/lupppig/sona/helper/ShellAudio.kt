package io.github.lupppig.sona.helper

import android.content.AttributionSource
import android.content.Context
import android.content.ContextWrapper
import android.media.AudioDeviceInfo
import android.media.AudioFormat
import android.media.AudioManager
import android.media.AudioPlaybackConfiguration
import android.os.Process

/**
 * The audio work, done in the helper process as the shell user, which
 * since Android 13 holds MODIFY_AUDIO_ROUTING. With it:
 * - getActivePlaybackConfigurations returns full configurations, with
 *   each player's UID and its PlayerProxy, instead of anonymised copies;
 * - an AudioPolicy with a mix matching an app's UID and rendering to a
 *   device moves that app's audio there.
 * These are system APIs, hidden from apps, so everything is reflection.
 */
internal class ShellAudio(val context: Context) {
    // android.media.audiopolicy constants, stable since Android 9.
    private val ruleMatchUid = 1 shl 2
    private val routeFlagRender = 1

    val am: AudioManager = AudioManager::class.java
        .getDeclaredConstructor(Context::class.java)
        .apply { isAccessible = true }
        .newInstance(context)

    /** Audio policies by UID, registered by this process; they end with it. */
    private val policies = mutableMapOf<Int, Any>()

    data class Player(val uid: Int, val pid: Int, val piid: Int, val usage: Int, val state: Int, val deviceId: Int, val config: AudioPlaybackConfiguration)

    fun players(): List<Player> {
        val cls = AudioPlaybackConfiguration::class.java
        return am.activePlaybackConfigurations.map { c ->
            Player(
                uid = cls.getMethod("getClientUid").invoke(c) as Int,
                pid = cls.getMethod("getClientPid").invoke(c) as Int,
                piid = cls.getMethod("getPlayerInterfaceId").invoke(c) as Int,
                usage = c.audioAttributes.usage,
                state = cls.getMethod("getPlayerState").invoke(c) as Int,
                deviceId = c.audioDeviceInfo?.id ?: 0,
                config = c,
            )
        }
    }

    fun routed(uid: Int) = policies.containsKey(uid)

    /** Saved routes: the output each app, by UID, should play on. */
    private val wanted = mutableMapOf<Int, Output>()
    private val routedTo = mutableMapOf<Int, Int>() // UID to device ID

    /** Replaces the saved routes and applies them. */
    fun setRoutes(routes: Map<Int, Output>) {
        wanted.clear()
        wanted.putAll(routes)
        apply()
    }

    /**
     * Makes the registered policies match the saved routes on the outputs
     * connected now. Called when routes change and when outputs come and
     * go: an app whose output is gone plays where Android chooses until it
     * returns.
     */
    fun apply() {
        val devices = am.getDevices(AudioManager.GET_DEVICES_OUTPUTS)
        for (uid in policies.keys.toList()) if (uid !in wanted) reset(uid)
        for ((uid, out) in wanted) {
            val d = devices.firstOrNull { out.matches(it) }
            try {
                if (d == null && out.type == AudioDeviceInfo.TYPE_BLUETOOTH_A2DP && activateBluetooth(out.address)) {
                    // The output comes back as a new device; its callback
                    // applies the route.
                    continue
                }
                if (d == null) {
                    reset(uid)
                } else if (routedTo[uid] != d.id) {
                    route(uid, d.id)
                }
            } catch (e: Exception) {
                // One app's route failing mustn't stop the others.
                android.util.Log.e("SonaHelper", "routing uid $uid failed", e)
            }
        }
    }

    /**
     * Makes the connected Bluetooth device with the given address the
     * active audio device again. Android deactivates Bluetooth audio when
     * wired earphones connect, so a route to it would otherwise stop.
     * Needs BLUETOOTH_PRIVILEGED, the shell user's. Returns whether the
     * device was connected and made active.
     */
    fun activateBluetooth(address: String): Boolean {
        val adapter = bluetooth ?: return false
        val device = adapter.bondedDevices.firstOrNull { it.address.equals(address, ignoreCase = true) } ?: return false
        val connected = device.javaClass.getMethod("isConnected").invoke(device) as Boolean
        if (!connected) return false
        val ok = adapter.javaClass.getMethod("setActiveDevice", android.bluetooth.BluetoothDevice::class.java, Int::class.javaPrimitiveType)
            .invoke(adapter, device, 0) as Boolean // ACTIVE_DEVICE_AUDIO
        android.util.Log.i("SonaHelper", "made ${device.address} the active audio device again: $ok")
        return ok
    }

    // No default adapter in an app_process: build the manager with this
    // context's shell identity.
    private val bluetooth: android.bluetooth.BluetoothAdapter? by lazy {
        android.bluetooth.BluetoothManager::class.java
            .getDeclaredConstructor(Context::class.java)
            .apply { isAccessible = true }.newInstance(context).adapter
    }

    // --- Per-app volume ----------------------------------------------------

    /** Gains by UID, in [0, 1], already 0 for muted apps. */
    private val volumes = mutableMapOf<Int, Float>()
    /** What each player, by its piid, was last set to, so each is set once. */
    private val applied = mutableMapOf<Int, Float>()

    /**
     * Replaces the per-app volumes and applies them to the apps' players.
     * Apps no longer listed get full volume back.
     */
    fun setVolumes(vs: Map<Int, Float>) {
        val dropped = volumes.keys - vs.keys
        volumes.clear()
        volumes.putAll(vs)
        for (p in players()) if (p.uid in dropped) setPlayerVolume(p, 1f)
        applyVolumes()
    }

    /**
     * Sets each player of an app with a volume to that volume, once per
     * player and value. Apps create players all the time, for a new track
     * or an ad, so this runs on every playback change.
     */
    fun applyVolumes() {
        val live = mutableSetOf<Int>()
        for (p in players()) {
            live += p.piid
            val v = volumes[p.uid] ?: continue
            if (applied[p.piid] != v) setPlayerVolume(p, v)
        }
        applied.keys.retainAll(live)
    }

    private fun setPlayerVolume(p: Player, v: Float) {
        try {
            val proxy = AudioPlaybackConfiguration::class.java.getMethod("getPlayerProxy").invoke(p.config) ?: return
            proxy.javaClass.getMethod("setVolume", Float::class.javaPrimitiveType).invoke(proxy, v)
            applied[p.piid] = v
        } catch (e: Exception) {
            // The player may have just been released.
            android.util.Log.w("SonaHelper", "setting player ${p.piid} of uid ${p.uid} to $v failed", e)
        }
    }

    /** Applies volumes to new players as apps create them, then calls changed. */
    fun followPlayers(handler: android.os.Handler, changed: () -> Unit) {
        am.registerAudioPlaybackCallback(object : AudioManager.AudioPlaybackCallback() {
            override fun onPlaybackConfigChanged(configs: MutableList<AudioPlaybackConfiguration>) {
                applyVolumes()
                changed()
            }
        }, handler)
    }

    /** Re-applies saved routes whenever outputs are added or removed. */
    fun followDevices(handler: android.os.Handler, changed: () -> Unit) {
        am.registerAudioDeviceCallback(object : android.media.AudioDeviceCallback() {
            override fun onAudioDevicesAdded(added: Array<out AudioDeviceInfo>) {
                apply()
                changed()
            }
            override fun onAudioDevicesRemoved(removed: Array<out AudioDeviceInfo>) {
                apply()
                changed()
            }
        }, handler)
    }

    /** The output devices apps can be routed to, connected now. */
    fun outputs(): List<AudioDeviceInfo> =
        am.getDevices(AudioManager.GET_DEVICES_OUTPUTS).filter { it.isSink && it.type in ROUTABLE }

    /** Plays everything from uid on the output device with the given ID. */
    fun route(uid: Int, deviceId: Int) {
        val device = am.getDevices(AudioManager.GET_DEVICES_OUTPUTS).firstOrNull { it.id == deviceId }
            ?: error("no output device $deviceId")
        reset(uid)

        val ruleBuilder = Class.forName("android.media.audiopolicy.AudioMixingRule\$Builder")
            .getConstructor().newInstance()
        ruleBuilder.javaClass.getMethod("addMixRule", Int::class.javaPrimitiveType, Any::class.java)
            .invoke(ruleBuilder, ruleMatchUid, uid)
        val rule = ruleBuilder.javaClass.getMethod("build").invoke(ruleBuilder)

        val ruleClass = Class.forName("android.media.audiopolicy.AudioMixingRule")
        val mixBuilder = Class.forName("android.media.audiopolicy.AudioMix\$Builder")
            .getConstructor(ruleClass).newInstance(rule)
        mixBuilder.javaClass.getMethod("setRouteFlags", Int::class.javaPrimitiveType).invoke(mixBuilder, routeFlagRender)
        mixBuilder.javaClass.getMethod("setDevice", AudioDeviceInfo::class.java).invoke(mixBuilder, device)
        // Without a format, the mix gets one with no channel mask, which the
        // audio service rejects. For a mix that renders to a device, the
        // format doesn't convert anything.
        val format = AudioFormat.Builder()
            .setEncoding(AudioFormat.ENCODING_PCM_16BIT)
            .setSampleRate(48000)
            .setChannelMask(AudioFormat.CHANNEL_OUT_STEREO)
            .build()
        mixBuilder.javaClass.getMethod("setFormat", AudioFormat::class.java).invoke(mixBuilder, format)
        val mix = mixBuilder.javaClass.getMethod("build").invoke(mixBuilder)

        val policyBuilder = Class.forName("android.media.audiopolicy.AudioPolicy\$Builder")
            .getConstructor(Context::class.java).newInstance(context)
        policyBuilder.javaClass.getMethod("addMix", Class.forName("android.media.audiopolicy.AudioMix"))
            .invoke(policyBuilder, mix)
        val policy = policyBuilder.javaClass.getMethod("build").invoke(policyBuilder)!!

        val policyClass = Class.forName("android.media.audiopolicy.AudioPolicy")
        val result = AudioManager::class.java.getMethod("registerAudioPolicy", policyClass).invoke(am, policy) as Int
        // AudioManager.SUCCESS, a hidden constant.
        check(result == 0) { "registerAudioPolicy returned $result" }
        policies[uid] = policy
        routedTo[uid] = deviceId
    }

    fun reset(uid: Int): Boolean {
        routedTo.remove(uid)
        val policy = policies.remove(uid) ?: return false
        val policyClass = Class.forName("android.media.audiopolicy.AudioPolicy")
        AudioManager::class.java.getMethod("unregisterAudioPolicy", policyClass).invoke(am, policy)
        return true
    }

    companion object {
        /** Devices that play an app's media: not call, echo or virtual ones. */
        private val ROUTABLE = setOf(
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

        /**
         * A Context for a process started with app_process, which has none:
         * the system context, presented as the shell package, so the audio
         * service attributes calls to the shell user that makes them.
         */
        fun shellContext(): Context {
            val at = Class.forName("android.app.ActivityThread")
            val thread = at.getDeclaredConstructor().apply { isAccessible = true }.newInstance()
            at.getDeclaredField("sCurrentActivityThread").apply { isAccessible = true }.set(null, thread)
            at.getDeclaredField("mSystemThread").apply { isAccessible = true }.setBoolean(thread, true)
            val system = at.getDeclaredMethod("getSystemContext").invoke(thread) as Context
            // Connects the framework to updatable system modules, such as
            // Bluetooth, as app processes do when they start.
            at.getDeclaredMethod("initializeMainlineModules").invoke(null)
            return ShellContext(system)
        }
    }
}

private const val SHELL_PACKAGE = "com.android.shell"

private class ShellContext(base: Context) : ContextWrapper(base) {
    override fun getPackageName() = SHELL_PACKAGE
    override fun getOpPackageName() = SHELL_PACKAGE
    override fun getAttributionSource(): AttributionSource =
        AttributionSource.Builder(Process.myUid()).setPackageName(SHELL_PACKAGE).build()
    override fun getApplicationContext() = this
}

/** A device's name as people know it: Bluetooth and USB devices by their own. */
internal fun outputName(d: AudioDeviceInfo): String = when (d.type) {
    AudioDeviceInfo.TYPE_BUILTIN_SPEAKER -> "Speaker"
    AudioDeviceInfo.TYPE_BUILTIN_EARPIECE -> "Earpiece"
    AudioDeviceInfo.TYPE_WIRED_HEADSET, AudioDeviceInfo.TYPE_WIRED_HEADPHONES -> "Earphones"
    AudioDeviceInfo.TYPE_HDMI -> "HDMI"
    else -> d.productName?.toString()?.takeIf { it.isNotBlank() } ?: "Output ${d.id}"
}
