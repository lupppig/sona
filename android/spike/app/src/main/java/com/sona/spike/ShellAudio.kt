package com.sona.spike

import android.content.Context
import android.media.AudioDeviceInfo
import android.media.AudioManager
import android.media.AudioPlaybackConfiguration
import android.os.IBinder
import org.lsposed.hiddenapibypass.HiddenApiBypass
import rikka.shizuku.ShizukuBinderWrapper
import rikka.shizuku.SystemServiceHelper

/**
 * Calls the audio service as the shell user, through Shizuku, and wraps
 * the system APIs the spike tests. They are hidden from normal apps, so
 * everything here is reflection.
 *
 * Since Android 13 the shell user holds MODIFY_AUDIO_ROUTING. With it:
 * - getActivePlaybackConfigurations returns full configurations, with
 *   each player's UID and its PlayerProxy, instead of anonymised copies;
 * - an AudioPolicy with a mix matching an app's UID and rendering to a
 *   device moves that app's audio there.
 */
object ShellAudio {
    // android.media.audiopolicy constants, stable since Android 9.
    private const val RULE_MATCH_UID = 1 shl 2
    private const val ROUTE_FLAG_RENDER = 1

    /** Lifts the hidden API restrictions for this process. Call once. */
    fun allowHiddenApis() {
        HiddenApiBypass.addHiddenApiExemptions("L")
    }

    /**
     * Makes every AudioManager in this process call the audio service
     * through Shizuku, as the shell user.
     */
    fun useShellIdentity(context: Context) {
        val binder: IBinder = SystemServiceHelper.getSystemService(Context.AUDIO_SERVICE)
        val stub = Class.forName("android.media.IAudioService\$Stub")
        val service = stub.getMethod("asInterface", IBinder::class.java)
            .invoke(null, ShizukuBinderWrapper(binder))
        val field = AudioManager::class.java.getDeclaredField("sService")
        field.isAccessible = true
        field.set(null, service)
        // Make sure the static is used from now on.
        context.getSystemService(AudioManager::class.java)
    }

    data class Player(
        val uid: Int,
        val pid: Int,
        val usage: Int,
        val state: Int,
        val device: AudioDeviceInfo?,
        val config: AudioPlaybackConfiguration,
    )

    fun players(am: AudioManager): List<Player> =
        am.activePlaybackConfigurations.map { c ->
            val cls = AudioPlaybackConfiguration::class.java
            Player(
                uid = cls.getMethod("getClientUid").invoke(c) as Int,
                pid = cls.getMethod("getClientPid").invoke(c) as Int,
                usage = c.audioAttributes.usage,
                state = cls.getMethod("getPlayerState").invoke(c) as Int,
                device = c.audioDeviceInfo,
                config = c,
            )
        }

    /** Sets a player's own volume, as its app would. */
    fun setPlayerVolume(p: Player, volume: Float) {
        val proxy = AudioPlaybackConfiguration::class.java.getMethod("getPlayerProxy").invoke(p.config)
            ?: error("no PlayerProxy: the configuration is anonymised, so the shell identity isn't in use")
        proxy.javaClass.getMethod("setVolume", Float::class.javaPrimitiveType).invoke(proxy, volume)
    }

    /**
     * Registers an audio policy that plays everything from uid on device.
     * Returns the policy, to unregister later.
     */
    fun route(context: Context, am: AudioManager, uid: Int, device: AudioDeviceInfo): Any {
        val ruleBuilder = Class.forName("android.media.audiopolicy.AudioMixingRule\$Builder")
            .getConstructor().newInstance()
        ruleBuilder.javaClass.getMethod("addMixRule", Int::class.javaPrimitiveType, Any::class.java)
            .invoke(ruleBuilder, RULE_MATCH_UID, uid)
        val rule = ruleBuilder.javaClass.getMethod("build").invoke(ruleBuilder)

        val ruleClass = Class.forName("android.media.audiopolicy.AudioMixingRule")
        val mixBuilder = Class.forName("android.media.audiopolicy.AudioMix\$Builder")
            .getConstructor(ruleClass).newInstance(rule)
        mixBuilder.javaClass.getMethod("setRouteFlags", Int::class.javaPrimitiveType)
            .invoke(mixBuilder, ROUTE_FLAG_RENDER)
        mixBuilder.javaClass.getMethod("setDevice", AudioDeviceInfo::class.java).invoke(mixBuilder, device)
        val mix = mixBuilder.javaClass.getMethod("build").invoke(mixBuilder)

        val mixClass = Class.forName("android.media.audiopolicy.AudioMix")
        val policyBuilder = Class.forName("android.media.audiopolicy.AudioPolicy\$Builder")
            .getConstructor(Context::class.java).newInstance(context)
        policyBuilder.javaClass.getMethod("addMix", mixClass).invoke(policyBuilder, mix)
        val policy = policyBuilder.javaClass.getMethod("build").invoke(policyBuilder)!!

        val policyClass = Class.forName("android.media.audiopolicy.AudioPolicy")
        val result = AudioManager::class.java.getMethod("registerAudioPolicy", policyClass).invoke(am, policy) as Int
        // AudioManager.SUCCESS, a hidden constant.
        check(result == 0) { "registerAudioPolicy returned $result" }
        return policy
    }

    fun unroute(am: AudioManager, policy: Any) {
        val policyClass = Class.forName("android.media.audiopolicy.AudioPolicy")
        AudioManager::class.java.getMethod("unregisterAudioPolicy", policyClass).invoke(am, policy)
    }
}
