package io.github.lupppig.sona.helper;

import android.bluetooth.BluetoothAdapter;
import android.bluetooth.BluetoothDevice;
import android.bluetooth.BluetoothManager;
import android.content.AttributionSource;
import android.content.Context;
import android.content.ContextWrapper;
import android.media.AudioDeviceCallback;
import android.media.AudioDeviceInfo;
import android.media.AudioFormat;
import android.media.AudioManager;
import android.media.AudioPlaybackConfiguration;
import android.os.Handler;
import android.os.Process;
import android.util.Log;

import java.lang.reflect.Constructor;
import java.lang.reflect.Method;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

/**
 * The audio work, done as the shell user, which since Android 13 holds
 * MODIFY_AUDIO_ROUTING. With it:
 * <ul>
 * <li>getActivePlaybackConfigurations returns full configurations, with
 * each player's UID and its PlayerProxy, instead of anonymised copies;
 * <li>an AudioPolicy with a mix matching an app's UID and rendering to a
 * device moves that app's audio there.
 * </ul>
 * These are system APIs, hidden from apps, so they are reached by
 * reflection. Not thread safe: use it on the main looper.
 */
final class ShellAudio {
    private static final String TAG = "SonaHelper";
    // android.media.audiopolicy constants, stable since Android 9.
    private static final int RULE_MATCH_UID = 1 << 2;
    private static final int ROUTE_FLAG_RENDER = 1;
    /** AudioPlaybackConfiguration.PLAYER_STATE_STARTED. */
    static final int PLAYER_STARTED = 2;

    /** Devices that play an app's media: not call, echo or virtual ones. */
    private static final Set<Integer> ROUTABLE = new HashSet<>(Arrays.asList(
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
            AudioDeviceInfo.TYPE_DOCK));

    final Context context;
    final AudioManager am;

    /** Audio policies by UID, registered by this process; they end with it. */
    private final Map<Integer, Object> policies = new HashMap<>();
    /** Saved routes: the output each app, by UID, should play on. */
    private final Map<Integer, Protocol.Output> wanted = new HashMap<>();
    /** The device ID each routed app, by UID, was routed to. */
    private final Map<Integer, Integer> routedTo = new HashMap<>();
    /** Gains by UID, in [0, 1], already 0 for muted apps. */
    private final Map<Integer, Float> gains = new HashMap<>();
    /** What each player, by its piid, was last set to, so each is set once. */
    private final Map<Integer, Float> applied = new HashMap<>();
    private BluetoothAdapter bluetooth;

    ShellAudio(Context context) throws ReflectiveOperationException {
        this.context = context;
        Constructor<AudioManager> c = AudioManager.class.getDeclaredConstructor(Context.class);
        c.setAccessible(true);
        am = c.newInstance(context);
    }

    static final class Player {
        final int uid, piid, state, deviceId;
        final AudioPlaybackConfiguration config;

        Player(int uid, int piid, int state, int deviceId, AudioPlaybackConfiguration config) {
            this.uid = uid;
            this.piid = piid;
            this.state = state;
            this.deviceId = deviceId;
            this.config = config;
        }
    }

    List<Player> players() throws ReflectiveOperationException {
        Class<AudioPlaybackConfiguration> cls = AudioPlaybackConfiguration.class;
        Method uid = cls.getMethod("getClientUid");
        Method piid = cls.getMethod("getPlayerInterfaceId");
        Method state = cls.getMethod("getPlayerState");
        List<Player> out = new ArrayList<>();
        for (AudioPlaybackConfiguration c : am.getActivePlaybackConfigurations()) {
            AudioDeviceInfo d = c.getAudioDeviceInfo();
            out.add(new Player((int) uid.invoke(c), (int) piid.invoke(c), (int) state.invoke(c),
                    d == null ? 0 : d.getId(), c));
        }
        return out;
    }

    /** The output devices apps can be routed to, connected now. */
    List<AudioDeviceInfo> outputs() {
        List<AudioDeviceInfo> out = new ArrayList<>();
        for (AudioDeviceInfo d : am.getDevices(AudioManager.GET_DEVICES_OUTPUTS)) {
            if (d.isSink() && ROUTABLE.contains(d.getType())) out.add(d);
        }
        return out;
    }

    /** A device's name as people know it: Bluetooth and USB devices by their own. */
    static String outputName(AudioDeviceInfo d) {
        switch (d.getType()) {
            case AudioDeviceInfo.TYPE_BUILTIN_SPEAKER:
                return "Speaker";
            case AudioDeviceInfo.TYPE_BUILTIN_EARPIECE:
                return "Earpiece";
            case AudioDeviceInfo.TYPE_WIRED_HEADSET:
            case AudioDeviceInfo.TYPE_WIRED_HEADPHONES:
                return "Earphones";
            case AudioDeviceInfo.TYPE_HDMI:
                return "HDMI";
            default:
                CharSequence name = d.getProductName();
                return name != null && name.toString().trim().length() > 0 ? name.toString() : "Output " + d.getId();
        }
    }

    // --- Routes ----------------------------------------------------------

    /** Replaces the saved routes and applies them. */
    void setRoutes(Map<Integer, Protocol.Output> routes) {
        wanted.clear();
        wanted.putAll(routes);
        applyRoutes();
    }

    /**
     * Makes the registered policies match the saved routes on the outputs
     * connected now. Called when routes change and when outputs come and
     * go: an app whose output is gone plays where Android chooses until it
     * returns.
     */
    void applyRoutes() {
        AudioDeviceInfo[] devices = am.getDevices(AudioManager.GET_DEVICES_OUTPUTS);
        for (Integer uid : new ArrayList<>(policies.keySet())) {
            if (!wanted.containsKey(uid)) reset(uid);
        }
        for (Map.Entry<Integer, Protocol.Output> e : wanted.entrySet()) {
            int uid = e.getKey();
            Protocol.Output out = e.getValue();
            AudioDeviceInfo d = null;
            for (AudioDeviceInfo c : devices) {
                if (out.matches(c)) d = c;
            }
            try {
                if (d == null && out.type == AudioDeviceInfo.TYPE_BLUETOOTH_A2DP && activateBluetooth(out.address)) {
                    // The output comes back as a new device; its callback
                    // applies the route.
                    continue;
                }
                if (d == null) {
                    reset(uid);
                } else if (!Integer.valueOf(d.getId()).equals(routedTo.get(uid))) {
                    route(uid, d);
                }
            } catch (Exception ex) {
                // One app's route failing mustn't stop the others.
                Log.e(TAG, "routing uid " + uid + " failed", ex);
            }
        }
    }

    /** Plays everything from uid on device. */
    private void route(int uid, AudioDeviceInfo device) throws ReflectiveOperationException {
        reset(uid);
        Object ruleBuilder = Class.forName("android.media.audiopolicy.AudioMixingRule$Builder")
                .getConstructor().newInstance();
        ruleBuilder.getClass().getMethod("addMixRule", int.class, Object.class)
                .invoke(ruleBuilder, RULE_MATCH_UID, uid);
        Object rule = ruleBuilder.getClass().getMethod("build").invoke(ruleBuilder);

        Class<?> ruleClass = Class.forName("android.media.audiopolicy.AudioMixingRule");
        Object mixBuilder = Class.forName("android.media.audiopolicy.AudioMix$Builder")
                .getConstructor(ruleClass).newInstance(rule);
        mixBuilder.getClass().getMethod("setRouteFlags", int.class).invoke(mixBuilder, ROUTE_FLAG_RENDER);
        mixBuilder.getClass().getMethod("setDevice", AudioDeviceInfo.class).invoke(mixBuilder, device);
        // Without a format, the mix gets one with no channel mask, which the
        // audio service rejects. For a mix that renders to a device, the
        // format doesn't convert anything.
        AudioFormat format = new AudioFormat.Builder()
                .setEncoding(AudioFormat.ENCODING_PCM_16BIT)
                .setSampleRate(48000)
                .setChannelMask(AudioFormat.CHANNEL_OUT_STEREO)
                .build();
        mixBuilder.getClass().getMethod("setFormat", AudioFormat.class).invoke(mixBuilder, format);
        Object mix = mixBuilder.getClass().getMethod("build").invoke(mixBuilder);

        Object policyBuilder = Class.forName("android.media.audiopolicy.AudioPolicy$Builder")
                .getConstructor(Context.class).newInstance(context);
        policyBuilder.getClass().getMethod("addMix", Class.forName("android.media.audiopolicy.AudioMix"))
                .invoke(policyBuilder, mix);
        Object policy = policyBuilder.getClass().getMethod("build").invoke(policyBuilder);

        int result = (int) AudioManager.class.getMethod("registerAudioPolicy", policyClass()).invoke(am, policy);
        // AudioManager.SUCCESS, a hidden constant.
        if (result != 0) throw new IllegalStateException("registerAudioPolicy returned " + result);
        policies.put(uid, policy);
        routedTo.put(uid, device.getId());
        Log.i(TAG, "uid " + uid + " plays on " + outputName(device));
    }

    private boolean reset(int uid) {
        routedTo.remove(uid);
        Object policy = policies.remove(uid);
        if (policy == null) return false;
        try {
            AudioManager.class.getMethod("unregisterAudioPolicy", policyClass()).invoke(am, policy);
        } catch (ReflectiveOperationException e) {
            Log.e(TAG, "unregistering the route of uid " + uid + " failed", e);
        }
        return true;
    }

    static Class<?> policyClass() throws ClassNotFoundException {
        return Class.forName("android.media.audiopolicy.AudioPolicy");
    }

    /**
     * Makes the connected Bluetooth device with the given address the
     * active audio device again. Android deactivates Bluetooth audio when
     * wired earphones connect, so a route to it would otherwise stop.
     * Needs BLUETOOTH_PRIVILEGED, the shell user's. Returns whether the
     * device was connected and made active.
     */
    private boolean activateBluetooth(String address) throws ReflectiveOperationException {
        if (bluetooth == null) {
            // No default adapter in an app_process: build the manager with
            // this context's shell identity.
            Constructor<BluetoothManager> c = BluetoothManager.class.getDeclaredConstructor(Context.class);
            c.setAccessible(true);
            bluetooth = c.newInstance(context).getAdapter();
            if (bluetooth == null) return false;
        }
        for (BluetoothDevice device : bluetooth.getBondedDevices()) {
            if (!device.getAddress().equalsIgnoreCase(address)) continue;
            boolean connected = (boolean) device.getClass().getMethod("isConnected").invoke(device);
            if (!connected) return false;
            boolean ok = (boolean) bluetooth.getClass().getMethod("setActiveDevice", BluetoothDevice.class, int.class)
                    .invoke(bluetooth, device, 0); // ACTIVE_DEVICE_AUDIO
            Log.i(TAG, "made " + device.getAddress() + " the active audio device again: " + ok);
            return ok;
        }
        return false;
    }

    // --- Volume ----------------------------------------------------------

    /**
     * Replaces the per-app gains and applies them to the apps' players.
     * Apps no longer listed get full volume back.
     */
    void setGains(Map<Integer, Float> vs) throws ReflectiveOperationException {
        Set<Integer> dropped = new HashSet<>(gains.keySet());
        dropped.removeAll(vs.keySet());
        gains.clear();
        gains.putAll(vs);
        for (Player p : players()) {
            if (dropped.contains(p.uid)) setPlayerVolume(p, 1f);
        }
        applyGains();
    }

    /**
     * Sets each player of an app with a gain to that gain, once per player
     * and value. Apps create players all the time, for a new track or an
     * ad, so this runs on every playback change.
     */
    void applyGains() throws ReflectiveOperationException {
        Set<Integer> live = new HashSet<>();
        for (Player p : players()) {
            live.add(p.piid);
            Float g = gains.get(p.uid);
            if (g != null && !g.equals(applied.get(p.piid))) setPlayerVolume(p, g);
        }
        applied.keySet().retainAll(live);
    }

    private void setPlayerVolume(Player p, float v) {
        try {
            Object proxy = AudioPlaybackConfiguration.class.getMethod("getPlayerProxy").invoke(p.config);
            if (proxy == null) return;
            proxy.getClass().getMethod("setVolume", float.class).invoke(proxy, v);
            applied.put(p.piid, v);
        } catch (Exception e) {
            // The player may have just been released.
            Log.w(TAG, "setting player " + p.piid + " of uid " + p.uid + " to " + v + " failed", e);
        }
    }

    // --- Following changes -------------------------------------------------

    /**
     * Reapplies routes when outputs come and go, and gains when apps create
     * players, then runs changed. Callbacks arrive on handler's looper.
     */
    void follow(Handler handler, Runnable changed) {
        am.registerAudioDeviceCallback(new AudioDeviceCallback() {
            @Override
            public void onAudioDevicesAdded(AudioDeviceInfo[] added) {
                applyRoutes();
                changed.run();
            }

            @Override
            public void onAudioDevicesRemoved(AudioDeviceInfo[] removed) {
                applyRoutes();
                changed.run();
            }
        }, handler);
        am.registerAudioPlaybackCallback(new AudioManager.AudioPlaybackCallback() {
            @Override
            public void onPlaybackConfigChanged(List<AudioPlaybackConfiguration> configs) {
                try {
                    applyGains();
                } catch (ReflectiveOperationException e) {
                    Log.e(TAG, "applying volumes failed", e);
                }
                changed.run();
            }
        }, handler);
    }

    // --- The shell's context -------------------------------------------------

    private static final String SHELL_PACKAGE = "com.android.shell";

    /**
     * A Context for a process started with app_process, which has none:
     * the system context, presented as the shell package, so the audio
     * service attributes calls to the shell user that makes them.
     */
    static Context shellContext() throws ReflectiveOperationException {
        Class<?> at = Class.forName("android.app.ActivityThread");
        Constructor<?> c = at.getDeclaredConstructor();
        c.setAccessible(true);
        Object thread = c.newInstance();
        java.lang.reflect.Field current = at.getDeclaredField("sCurrentActivityThread");
        current.setAccessible(true);
        current.set(null, thread);
        java.lang.reflect.Field system = at.getDeclaredField("mSystemThread");
        system.setAccessible(true);
        system.setBoolean(thread, true);
        Context ctx = (Context) at.getDeclaredMethod("getSystemContext").invoke(thread);
        // Connects the framework to updatable system modules, such as
        // Bluetooth, as app processes do when they start.
        at.getDeclaredMethod("initializeMainlineModules").invoke(null);
        return new ShellContext(ctx);
    }

    private static final class ShellContext extends ContextWrapper {
        ShellContext(Context base) {
            super(base);
        }

        @Override
        public String getPackageName() {
            return SHELL_PACKAGE;
        }

        @Override
        public String getOpPackageName() {
            return SHELL_PACKAGE;
        }

        @Override
        public AttributionSource getAttributionSource() {
            return new AttributionSource.Builder(Process.myUid()).setPackageName(SHELL_PACKAGE).build();
        }

        @Override
        public Context getApplicationContext() {
            return this;
        }
    }
}
