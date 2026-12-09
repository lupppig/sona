package io.github.lupppig.sona.helper;

import android.content.Context;
import android.media.AudioAttributes;
import android.media.AudioFocusInfo;
import android.media.AudioManager;
import android.media.audiopolicy.AudioPolicy;
import android.util.Log;

import java.util.Arrays;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Map;
import java.util.Set;

/**
 * An audio focus policy that lets apps play together.
 *
 * <p>Normally, when an app starts playing, Android tells the app that had
 * audio focus that it lost it, and that app pauses: Spotify stops when a
 * YouTube video starts. With Sona routing apps to different outputs, that
 * is wrong. Registered as the external focus policy (which needs
 * MODIFY_AUDIO_ROUTING, the shell user's), this decides focus instead:
 * every request is granted and no one is told to stop, except that calls,
 * ringtones, alarms and the assistant still pause everyone else, who are
 * given focus back when they end.
 *
 * <p>If the helper exits, Android takes focus decisions back. Callbacks
 * arrive on the main looper.
 */
final class SharedFocus extends AudioPolicy.AudioPolicyFocusListener {
    private static final String TAG = "SonaHelper";
    private static final Set<Integer> INTERRUPTING = new HashSet<>(Arrays.asList(
            AudioAttributes.USAGE_VOICE_COMMUNICATION,
            AudioAttributes.USAGE_VOICE_COMMUNICATION_SIGNALLING,
            AudioAttributes.USAGE_NOTIFICATION_RINGTONE,
            AudioAttributes.USAGE_ALARM,
            AudioAttributes.USAGE_ASSISTANT));

    private final AudioManager am;
    private Object policy;
    private final Map<String, AudioFocusInfo> holders = new HashMap<>(); // by client ID
    private final Set<String> interrupters = new HashSet<>();
    private final Map<String, AudioFocusInfo> interrupted = new HashMap<>();

    private SharedFocus(AudioManager am) {
        this.am = am;
    }

    @Override
    public void onAudioFocusRequest(AudioFocusInfo afi, int requestResult) {
        try {
            int usage = usage(afi);
            if (INTERRUPTING.contains(usage)) {
                interrupters.add(afi.getClientId());
                for (Map.Entry<String, AudioFocusInfo> h : holders.entrySet()) {
                    String id = h.getKey();
                    if (!id.equals(afi.getClientId()) && !interrupted.containsKey(id)) {
                        dispatch(h.getValue(), AudioManager.AUDIOFOCUS_LOSS_TRANSIENT);
                        interrupted.put(id, h.getValue());
                    }
                }
            }
            holders.put(afi.getClientId(), afi);
            AudioManager.class.getMethod("setFocusRequestResult", AudioFocusInfo.class, int.class, ShellAudio.policyClass())
                    .invoke(am, afi, AudioManager.AUDIOFOCUS_REQUEST_GRANTED, policy);
            Log.i(TAG, "granted focus to " + afi.getPackageName() + " (usage " + usage + ")");
        } catch (ReflectiveOperationException e) {
            Log.e(TAG, "granting focus to " + afi.getPackageName() + " failed", e);
        }
    }

    @Override
    public void onAudioFocusAbandon(AudioFocusInfo afi) {
        holders.remove(afi.getClientId());
        interrupted.remove(afi.getClientId());
        if (interrupters.remove(afi.getClientId()) && interrupters.isEmpty()) {
            for (AudioFocusInfo h : interrupted.values()) {
                try {
                    dispatch(h, AudioManager.AUDIOFOCUS_GAIN);
                } catch (ReflectiveOperationException e) {
                    Log.e(TAG, "giving focus back to " + h.getPackageName() + " failed", e);
                }
            }
            interrupted.clear();
        }
    }

    private void dispatch(AudioFocusInfo afi, int change) throws ReflectiveOperationException {
        AudioManager.class.getMethod("dispatchAudioFocusChange", AudioFocusInfo.class, int.class, ShellAudio.policyClass())
                .invoke(am, afi, change, policy);
        Log.i(TAG, "told " + afi.getPackageName() + ": focus change " + change);
    }

    private static int usage(AudioFocusInfo afi) throws ReflectiveOperationException {
        return ((AudioAttributes) AudioFocusInfo.class.getMethod("getAttributes").invoke(afi)).getUsage();
    }

    /** Registers the policy and returns it, to unregister later. */
    static Object register(Context context, AudioManager am) throws ReflectiveOperationException {
        SharedFocus listener = new SharedFocus(am);
        Object builder = Class.forName("android.media.audiopolicy.AudioPolicy$Builder")
                .getConstructor(Context.class).newInstance(context);
        builder.getClass().getMethod("setAudioPolicyFocusListener", AudioPolicy.AudioPolicyFocusListener.class)
                .invoke(builder, listener);
        builder.getClass().getMethod("setIsAudioFocusPolicy", boolean.class).invoke(builder, true);
        Object policy = builder.getClass().getMethod("build").invoke(builder);
        listener.policy = policy;
        int result = (int) AudioManager.class.getMethod("registerAudioPolicy", ShellAudio.policyClass()).invoke(am, policy);
        if (result != 0) throw new IllegalStateException("registerAudioPolicy (focus) returned " + result);
        return policy;
    }

    static void unregister(AudioManager am, Object policy) throws ReflectiveOperationException {
        AudioManager.class.getMethod("unregisterAudioPolicy", ShellAudio.policyClass()).invoke(am, policy);
    }
}
