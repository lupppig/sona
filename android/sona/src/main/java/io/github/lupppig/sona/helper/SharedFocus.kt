package io.github.lupppig.sona.helper

import android.content.Context
import android.media.AudioAttributes
import android.media.AudioFocusInfo
import android.media.AudioManager
import android.media.audiopolicy.AudioPolicy
import android.util.Log

/**
 * An audio focus policy that lets apps play together.
 *
 * Normally, when an app starts playing, Android tells the app that had
 * audio focus that it lost it, and that app pauses: Spotify stops when a
 * YouTube video starts. With Sona routing apps to different outputs, that
 * is wrong. Registered as the external focus policy (which needs
 * MODIFY_AUDIO_ROUTING, the shell user's), this decides focus instead:
 * every request is granted and no one is told to stop, except that calls,
 * ringtones, alarms and the assistant still pause everyone else, who are
 * given focus back when they end.
 *
 * If the helper exits, Android takes focus decisions back.
 */
internal class SharedFocus private constructor(private val am: AudioManager) : AudioPolicy.AudioPolicyFocusListener() {
    private lateinit var policy: Any
    private val holders = mutableMapOf<String, AudioFocusInfo>() // by client ID
    private val interrupters = mutableSetOf<String>()
    private val interrupted = mutableMapOf<String, AudioFocusInfo>()

    override fun onAudioFocusRequest(afi: AudioFocusInfo, requestResult: Int) {
        val usage = usage(afi)
        if (usage in interrupting) {
            interrupters += afi.clientId
            for ((id, h) in holders) {
                if (id != afi.clientId && id !in interrupted) {
                    dispatch(h, AudioManager.AUDIOFOCUS_LOSS_TRANSIENT)
                    interrupted[id] = h
                }
            }
        }
        holders[afi.clientId] = afi
        grant(afi)
        Log.i(TAG, "granted focus to ${afi.packageName} (usage $usage)")
    }

    override fun onAudioFocusAbandon(afi: AudioFocusInfo) {
        holders.remove(afi.clientId)
        interrupted.remove(afi.clientId)
        if (interrupters.remove(afi.clientId) && interrupters.isEmpty()) {
            for (h in interrupted.values) dispatch(h, AudioManager.AUDIOFOCUS_GAIN)
            interrupted.clear()
        }
        Log.i(TAG, "${afi.packageName} abandoned focus")
    }

    private fun grant(afi: AudioFocusInfo) {
        AudioManager::class.java.getMethod("setFocusRequestResult", AudioFocusInfo::class.java, Int::class.javaPrimitiveType, policyClass)
            .invoke(am, afi, AudioManager.AUDIOFOCUS_REQUEST_GRANTED, policy)
    }

    private fun dispatch(afi: AudioFocusInfo, change: Int) {
        AudioManager::class.java.getMethod("dispatchAudioFocusChange", AudioFocusInfo::class.java, Int::class.javaPrimitiveType, policyClass)
            .invoke(am, afi, change, policy)
        Log.i(TAG, "told ${afi.packageName}: focus change $change")
    }

    private fun usage(afi: AudioFocusInfo): Int =
        (AudioFocusInfo::class.java.getMethod("getAttributes").invoke(afi) as AudioAttributes).usage

    companion object {
        private const val TAG = "SonaHelper"
        private val policyClass = Class.forName("android.media.audiopolicy.AudioPolicy")
        private val interrupting = setOf(
            AudioAttributes.USAGE_VOICE_COMMUNICATION,
            AudioAttributes.USAGE_VOICE_COMMUNICATION_SIGNALLING,
            AudioAttributes.USAGE_NOTIFICATION_RINGTONE,
            AudioAttributes.USAGE_ALARM,
            AudioAttributes.USAGE_ASSISTANT,
        )

        /** Registers the policy and returns it, to unregister later. */
        fun register(context: Context, am: AudioManager): Any {
            val listener = SharedFocus(am)
            val builder = Class.forName("android.media.audiopolicy.AudioPolicy\$Builder")
                .getConstructor(Context::class.java).newInstance(context)
            builder.javaClass.getMethod("setAudioPolicyFocusListener", AudioPolicy.AudioPolicyFocusListener::class.java)
                .invoke(builder, listener)
            builder.javaClass.getMethod("setIsAudioFocusPolicy", Boolean::class.javaPrimitiveType).invoke(builder, true)
            val policy = builder.javaClass.getMethod("build").invoke(builder)!!
            listener.policy = policy
            val result = AudioManager::class.java.getMethod("registerAudioPolicy", policyClass).invoke(am, policy) as Int
            check(result == 0) { "registerAudioPolicy (focus) returned $result" }
            return policy
        }

        fun unregister(am: AudioManager, policy: Any) {
            AudioManager::class.java.getMethod("unregisterAudioPolicy", policyClass).invoke(am, policy)
        }
    }
}
