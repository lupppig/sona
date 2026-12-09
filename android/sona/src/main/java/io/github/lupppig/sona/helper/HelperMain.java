package io.github.lupppig.sona.helper;

import android.content.Context;
import android.media.AudioDeviceInfo;
import android.os.Build;
import android.os.Handler;
import android.os.Looper;
import android.os.Process;
import android.util.Log;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.BufferedReader;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStreamReader;
import java.io.OutputStreamWriter;
import java.io.PrintWriter;
import java.net.InetAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.List;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.FutureTask;

/**
 * Sona's privileged helper. It runs as the shell user, started from the
 * host app's own APK with the command platform/android's HelperCommand
 * returns:
 *
 * <pre>
 * CLASSPATH=&lt;apk&gt; app_process /system/bin io.github.lupppig.sona.helper.HelperMain &lt;package&gt;
 * </pre>
 *
 * <p>It does only what needs the shell user's permissions or Android's
 * Java framework: it lists outputs, apps and players, applies the
 * settings it is sent, and reports changes. Everything else, and the
 * protocol's description, is in Go, in platform/android. It is plain Java
 * so that Go apps built with gogio can carry it as a jar.
 *
 * <p>It listens on a port of 127.0.0.1, which it publishes in the system
 * property debug.sona.&lt;package&gt;: only the shell user and the system
 * may set it, and every app may read it. It serves only the host app,
 * the shell user (adb, including adb forward from a computer) and root,
 * which it tells apart by the UID that owns the other end of each
 * connection.
 */
public final class HelperMain {
    private static final String TAG = "SonaHelper";
    /** The shell user's UID; adb runs as it. */
    private static final int SHELL_UID = 2000;
    /** Where the last settings are kept, readable only by the shell user. */
    private static final File STATE_DIR = new File("/data/local/tmp/sona");

    private static final List<PrintWriter> watchers = new CopyOnWriteArrayList<>();
    private static Handler main;
    private static ShellAudio audio;
    private static Apps apps;
    private static String app;
    /** The shared-focus policy while it is on; only touched on the main looper. */
    private static Object focusPolicy;

    private HelperMain() {}

    public static void main(String[] args) throws Exception {
        if (args.length != 1) {
            System.err.println("usage: app_process /system/bin " + HelperMain.class.getName() + " <app package>");
            System.exit(2);
        }
        app = args[0];
        Looper.prepareMainLooper();
        main = new Handler(Looper.getMainLooper());
        Context context = ShellAudio.shellContext();
        audio = new ShellAudio(context);
        apps = new Apps(context);
        if (apps.uid(app) < 0) {
            System.err.println(app + " isn't installed");
            System.exit(1);
        }
        audio.follow(main, HelperMain::changed);

        replaceOlderHelper();
        ServerSocket server = new ServerSocket(0, 8, InetAddress.getByAddress(new byte[]{127, 0, 0, 1}));
        restoreState();
        setProperty(property(app), Integer.toString(server.getLocalPort()));
        log("helper for " + app + " started as uid " + Process.myUid() + " on port " + server.getLocalPort());

        Thread accept = new Thread(() -> {
            while (true) {
                try {
                    Socket s = server.accept();
                    new Thread(() -> serve(s, server.getLocalPort()), "client").start();
                } catch (IOException e) {
                    Log.e(TAG, "accepting failed", e);
                    System.exit(1);
                }
            }
        }, "accept");
        accept.start();
        Looper.loop();
    }

    /** The property a helper publishes its port in, for the app with package pkg. */
    static String property(String pkg) {
        return "debug.sona." + pkg;
    }

    /** Asks a helper already running for this app to exit, so one helper routes it. */
    private static void replaceOlderHelper() {
        String port = getProperty(property(app));
        if (port.isEmpty()) return;
        try (Socket s = new Socket(InetAddress.getByAddress(new byte[]{127, 0, 0, 1}), Integer.parseInt(port))) {
            s.setSoTimeout(3000);
            PrintWriter out = new PrintWriter(new OutputStreamWriter(s.getOutputStream(), StandardCharsets.UTF_8), true);
            out.println(new JSONObject().put("cmd", "exit").put("protocol", Protocol.VERSION));
            new BufferedReader(new InputStreamReader(s.getInputStream(), StandardCharsets.UTF_8)).readLine();
            log("asked the helper on port " + port + " to exit");
        } catch (Exception e) {
            // None is running there, as after a reboot.
        }
    }

    private static final Runnable notifyWatchers = () -> {
        for (PrintWriter w : watchers) {
            w.println("{\"event\":\"changed\"}");
            if (w.checkError()) watchers.remove(w);
        }
    };

    /** Tells watchers about a change; a burst of changes is one. */
    private static void changed() {
        main.removeCallbacks(notifyWatchers);
        main.postDelayed(notifyWatchers, 300);
    }

    private static void serve(Socket s, int serverPort) {
        try (Socket c = s) {
            int uid = Peers.uid(c.getPort(), serverPort);
            if (uid != apps.uid(app) && uid != SHELL_UID && uid != 0) {
                log("refused a client of uid " + uid);
                return;
            }
            BufferedReader in = new BufferedReader(new InputStreamReader(c.getInputStream(), StandardCharsets.UTF_8));
            PrintWriter out = new PrintWriter(new OutputStreamWriter(c.getOutputStream(), StandardCharsets.UTF_8), true);
            String line = in.readLine();
            if (line == null) return;
            JSONObject req = new JSONObject(line);
            String cmd = req.optString("cmd");
            // exit is understood whatever the version, so a newer helper
            // can replace this one.
            if (!cmd.equals("exit") && req.optInt("protocol") != Protocol.VERSION) {
                out.println(new JSONObject().put("error", "this helper speaks protocol " + Protocol.VERSION + ", not "
                        + req.optInt("protocol") + ": it was started from another version of the app; start it again"));
                return;
            }
            if (cmd.equals("watch")) {
                // Kept open: changes are written to it until the client closes.
                watchers.add(out);
                try {
                    while (in.read() != -1) {
                        // until the client closes
                    }
                } finally {
                    watchers.remove(out);
                }
                return;
            }
            if (cmd.equals("exit") && uid != SHELL_UID && uid != 0) {
                out.println(new JSONObject().put("error", "only adb may stop the helper"));
                return;
            }
            // Audio policies use the main looper; keep all audio work on it.
            FutureTask<JSONObject> task = new FutureTask<>(() -> handle(req));
            main.post(task);
            JSONObject reply;
            try {
                reply = task.get();
            } catch (Exception e) {
                Throwable cause = e;
                while (cause.getCause() != null) cause = cause.getCause();
                Log.e(TAG, "request " + cmd + " failed", e);
                reply = new JSONObject().put("error", cause.getClass().getSimpleName() + ": " + cause.getMessage());
            }
            out.println(reply);
            if (cmd.equals("exit")) {
                log("exiting, as asked");
                System.exit(0);
            }
        } catch (Exception e) {
            Log.w(TAG, "a client failed", e);
        }
    }

    private static JSONObject handle(JSONObject req) throws Exception {
        JSONObject reply = new JSONObject();
        String cmd = req.getString("cmd");
        switch (cmd) {
            case "hello":
                reply.put("uid", Process.myUid()).put("sdk", Build.VERSION.SDK_INT);
                break;
            case "outputs": {
                JSONArray list = new JSONArray();
                for (AudioDeviceInfo d : audio.outputs()) {
                    list.put(new JSONObject().put("type", d.getType()).put("address", d.getAddress())
                            .put("name", ShellAudio.outputName(d)).put("id", d.getId()));
                }
                reply.put("outputs", list);
                break;
            }
            case "apps": {
                JSONArray list = new JSONArray();
                for (Apps.App a : apps.list()) {
                    list.put(new JSONObject().put("package", a.pkg).put("label", a.label)
                            .put("uid", a.uid).put("likely", a.likely));
                }
                reply.put("apps", list);
                break;
            }
            case "players": {
                JSONArray list = new JSONArray();
                for (ShellAudio.Player p : audio.players()) {
                    list.put(new JSONObject().put("uid", p.uid).put("state", p.state).put("deviceId", p.deviceId));
                }
                reply.put("players", list);
                break;
            }
            case "apply":
                apply(req);
                saveState(req);
                break;
            case "exit":
                break;
            default:
                throw new IllegalArgumentException("unknown command " + cmd);
        }
        return reply.put("ok", true);
    }

    private static void apply(JSONObject req) throws Exception {
        Protocol.State state = Protocol.parseApply(req);
        audio.setRoutes(state.routes);
        audio.setGains(state.gains);
        if (state.playTogether && focusPolicy == null) {
            focusPolicy = SharedFocus.register(audio.context, audio.am);
        } else if (!state.playTogether && focusPolicy != null) {
            SharedFocus.unregister(audio.am, focusPolicy);
            focusPolicy = null;
        }
        log("applied " + state.routes.size() + " routes and " + state.gains.size()
                + " volumes; apps play together: " + state.playTogether);
    }

    // --- The last settings, applied again when the helper starts --------

    private static File stateFile() {
        return new File(STATE_DIR, app + ".json");
    }

    private static void saveState(JSONObject req) {
        try {
            if (!STATE_DIR.isDirectory() && !STATE_DIR.mkdirs()) throw new IOException("can't create " + STATE_DIR);
            File tmp = new File(STATE_DIR, app + ".json.tmp");
            try (FileOutputStream out = new FileOutputStream(tmp)) {
                out.write(req.toString().getBytes(StandardCharsets.UTF_8));
            }
            tmp.setReadable(false, false);
            tmp.setReadable(true, true);
            if (!tmp.renameTo(stateFile())) throw new IOException("can't replace " + stateFile());
        } catch (IOException e) {
            Log.w(TAG, "saving the settings failed", e);
        }
    }

    /**
     * Applies the settings the last helper for this app was sent. The app
     * sends them again when it next connects, by UID, which changes if it
     * is reinstalled.
     */
    private static void restoreState() {
        try {
            if (!stateFile().isFile()) return;
            JSONObject req = new JSONObject(new String(Files.readAllBytes(stateFile().toPath()), StandardCharsets.UTF_8));
            FutureTask<Void> task = new FutureTask<>(() -> {
                apply(req);
                return null;
            });
            main.post(task);
            // The main looper isn't running yet; it runs the task once it is.
        } catch (Exception e) {
            Log.w(TAG, "restoring the settings failed", e);
        }
    }

    // --- System properties ---------------------------------------------------

    private static void setProperty(String key, String value) throws ReflectiveOperationException {
        Class.forName("android.os.SystemProperties").getMethod("set", String.class, String.class)
                .invoke(null, key, value);
    }

    private static String getProperty(String key) {
        try {
            return (String) Class.forName("android.os.SystemProperties").getMethod("get", String.class)
                    .invoke(null, key);
        } catch (ReflectiveOperationException e) {
            return "";
        }
    }

    private static void log(String msg) {
        Log.i(TAG, msg);
        System.out.println(msg);
    }
}
