package android.media.audiopolicy;

/** Stub of a system API; see the module's build file. */
public class AudioPolicy {
    /** Receives audio focus requests when the policy decides focus. */
    public static abstract class AudioPolicyFocusListener {
        public void onAudioFocusGrant(android.media.AudioFocusInfo afi, int requestResult) {}
        public void onAudioFocusLoss(android.media.AudioFocusInfo afi, boolean wasNotified) {}
        public void onAudioFocusRequest(android.media.AudioFocusInfo afi, int requestResult) {}
        public void onAudioFocusAbandon(android.media.AudioFocusInfo afi) {}
    }
}
