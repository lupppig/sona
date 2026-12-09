package com.sona.spike

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.util.Log
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedReader
import java.io.InputStreamReader
import java.io.PrintWriter
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.security.SecureRandom
import java.util.concurrent.FutureTask
import kotlin.concurrent.thread

// Sona's privileged helper, built into the app. It runs as Android's shell
// user, started from the app's own APK:
//
//   CLASSPATH=<apk> app_process /system/bin com.sona.spike.HelperMain
//
// over adb (USB for now; Wireless debugging from the app itself later).
// It listens on a loopback port and accepts only clients that present a
// random token, which it hands to the app with a broadcast that only the
// shell user and the system may send (HelperReceiver). Each connection
// carries the token, one JSON request and one JSON reply.

private const val TAG = "SonaHelper"
private const val APP = "com.sona.spike"
const val HELPER_STARTED = "$APP.HELPER_STARTED"

object HelperMain {
    /** The shared-focus policy while it is on; only touched on the main looper. */
    private var focusPolicy: Any? = null

    @JvmStatic
    fun main(args: Array<String>) {
        Looper.prepareMainLooper()
        val main = Handler(Looper.getMainLooper())
        val audio = ShellAudio(ShellAudio.shellContext())
        if (args.isNotEmpty()) {
            cli(args, audio)
            // Binder threads would keep the process alive.
            System.exit(0)
        }
        val token = ByteArray(24).also { SecureRandom().nextBytes(it) }.joinToString("") { "%02x".format(it) }
        audio.followDevices(main)
        val server = ServerSocket(0, 8, InetAddress.getLoopbackAddress())
        log("helper started as uid ${android.os.Process.myUid()} on port ${server.localPort}")

        thread(name = "accept") {
            while (true) {
                val s = server.accept()
                thread(name = "client") { serve(s, token, audio, main) }
            }
        }
        announce(server.localPort, token)
        Looper.loop()
    }

    private fun serve(s: Socket, token: String, audio: ShellAudio, main: Handler) = s.use {
        val input = BufferedReader(InputStreamReader(s.getInputStream()))
        val out = PrintWriter(s.getOutputStream(), true)
        if (input.readLine() != token) {
            log("refused a client without the token")
            return
        }
        val req = JSONObject(input.readLine() ?: return)
        // Audio policies use the main looper; keep all audio work on it.
        val task = FutureTask { handle(req, audio) }
        main.post(task)
        val reply = try {
            task.get()
        } catch (e: Exception) {
            val cause = generateSequence<Throwable>(e) { it.cause }.last()
            Log.e(TAG, "request $req failed", e)
            JSONObject().put("error", "${cause.javaClass.simpleName}: ${cause.message}")
        }
        out.println(reply.toString())
    }

    private fun handle(req: JSONObject, audio: ShellAudio): JSONObject {
        val reply = JSONObject()
        when (val cmd = req.getString("cmd")) {
            "hello" -> reply.put("uid", android.os.Process.myUid()).put("sdk", Build.VERSION.SDK_INT)
            "players" -> reply.put("players", JSONArray(audio.players().map {
                JSONObject().put("uid", it.uid).put("pid", it.pid).put("usage", it.usage)
                    .put("state", it.state).put("deviceId", it.deviceId).put("routed", audio.routed(it.uid))
            }))
            "route" -> {
                audio.route(req.getInt("uid"), req.getInt("deviceId"))
                log("routed uid ${req.getInt("uid")} to device ${req.getInt("deviceId")}")
            }
            "volume" -> {
                val n = audio.setVolume(req.getInt("uid"), req.getDouble("volume").toFloat())
                reply.put("players", n)
                log("set uid ${req.getInt("uid")} to ${req.getDouble("volume")} on $n players")
            }
            "reset" -> reply.put("wasRouted", audio.reset(req.getInt("uid")))
            "share-focus" -> {
                val on = req.getBoolean("on")
                if (on && focusPolicy == null) focusPolicy = SharedFocus.register(audio.context, audio.am)
                if (!on) focusPolicy?.let { SharedFocus.unregister(audio.am, it) }.also { focusPolicy = null }
                log("shared focus ${if (on) "on" else "off"}")
            }
            "status" -> reply.put("sharedFocus", focusPolicy != null)
            "set-routes" -> {
                val rs = req.getJSONArray("routes")
                audio.setRoutes((0 until rs.length()).map {
                    val r = rs.getJSONObject(it)
                    ShellAudio.Want(r.getInt("uid"), r.getInt("type"), r.getString("address"))
                })
                log("${rs.length()} saved routes applied")
            }
            else -> error("unknown command $cmd")
        }
        return reply.put("ok", true)
    }

    /**
     * Runs one request from the command line, for debugging over adb:
     *   devices | players | route <uid> <deviceId> [seconds] | volume <uid> <0..1>
     *   | share-focus [seconds] | bt-active <address>
     * A route lasts as long as the process, so route keeps it for the
     * given seconds (30 by default).
     */
    private fun cli(args: Array<String>, audio: ShellAudio) {
        try {
            when (args[0]) {
                "devices" -> for (d in audio.am.getDevices(android.media.AudioManager.GET_DEVICES_OUTPUTS)) {
                    println("${d.id}\ttype ${d.type}\t${d.productName}\t${d.address}")
                }
                "players" -> for (p in audio.players()) {
                    println("uid ${p.uid}\tpid ${p.pid}\tusage ${p.usage}\tstate ${p.state}\tdevice ${p.deviceId}")
                }
                "route" -> {
                    audio.route(args[1].toInt(), args[2].toInt())
                    val seconds = args.getOrNull(3)?.toLong() ?: 30
                    println("routed; holding for $seconds s")
                    Thread.sleep(seconds * 1000)
                    for (p in audio.players()) println("uid ${p.uid}\tdevice ${p.deviceId}\tstate ${p.state}")
                }
                "volume" -> println("set ${audio.setVolume(args[1].toInt(), args[2].toFloat())} players")
                "share-focus" -> {
                    // Focus callbacks arrive on the main looper, so run it
                    // until the time is up.
                    val seconds = args.getOrNull(1)?.toLong() ?: 60
                    SharedFocus.register(audio.context, audio.am)
                    println("apps share focus for $seconds s")
                    Handler(Looper.getMainLooper()).postDelayed({ System.exit(0) }, seconds * 1000)
                    Looper.loop()
                }
                "bt-active" -> {
                    // Android deactivates Bluetooth audio when wired
                    // earphones connect; make a connected device active again.
                    // No default adapter in an app_process: build the manager
                    // with the shell identity.
                    val manager = android.bluetooth.BluetoothManager::class.java
                        .getDeclaredConstructor(android.content.Context::class.java)
                        .apply { isAccessible = true }.newInstance(audio.context)
                    val adapter = manager.adapter
                    val device = adapter.bondedDevices.firstOrNull { it.address.equals(args[1], ignoreCase = true) }
                        ?: error("no bonded device ${args[1]}")
                    val ok = adapter.javaClass.getMethod("setActiveDevice", android.bluetooth.BluetoothDevice::class.java, Int::class.javaPrimitiveType)
                        .invoke(adapter, device, 0) // ACTIVE_DEVICE_AUDIO
                    println("setActiveDevice(${device.name}) = $ok")
                    Thread.sleep(2000)
                    for (d in audio.am.getDevices(android.media.AudioManager.GET_DEVICES_OUTPUTS)) {
                        println("${d.id}\ttype ${d.type}\t${d.productName}")
                    }
                }
                else -> println("unknown command ${args[0]}")
            }
        } catch (e: Throwable) {
            val cause = generateSequence(e) { it.cause }.last()
            println("FAILED: ${cause.javaClass.name}: ${cause.message}")
            e.printStackTrace(System.out)
        }
    }

    /** Tells the app where the helper listens, and its token. */
    private fun announce(port: Int, token: String) {
        val p = ProcessBuilder(
            "am", "broadcast", "--user", "0", "-a", HELPER_STARTED,
            "-n", "$APP/.HelperReceiver", "--ei", "port", "$port", "--es", "token", token,
        ).redirectErrorStream(true).start()
        val out = p.inputStream.bufferedReader().readText()
        log("announced to the app: ${out.trim().lines().lastOrNull()}")
    }

    private fun log(msg: String) {
        Log.i(TAG, msg)
        println(msg)
    }
}

/**
 * Receives the helper's port and token. Its permission is one only the
 * shell user and the system hold, so no other app can point Sona at a
 * helper of its own.
 */
class HelperReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != HELPER_STARTED) return
        HelperClient.save(context, intent.getIntExtra("port", 0), intent.getStringExtra("token") ?: return)
        // A new helper knows no routes: send the saved ones.
        val pending = goAsync()
        val app = context.applicationContext
        thread {
            try {
                RouteStore.push(app)
            } catch (e: Exception) {
                Log.e("SonaSpike", "sending saved routes failed", e)
            } finally {
                pending.finish()
            }
        }
    }
}

/** The app's side: one request per connection, on a background thread. */
object HelperClient {
    @Volatile
    var onChange: (() -> Unit)? = null

    fun save(context: Context, port: Int, token: String) {
        context.getSharedPreferences("helper", Context.MODE_PRIVATE).edit()
            .putInt("port", port).putString("token", token).apply()
        onChange?.invoke()
    }

    /** Sends req and returns the reply; throws if the helper isn't reachable. */
    fun call(context: Context, req: JSONObject): JSONObject {
        val prefs = context.getSharedPreferences("helper", Context.MODE_PRIVATE)
        val port = prefs.getInt("port", 0)
        val token = prefs.getString("token", null)
        check(port != 0 && token != null) { "the helper hasn't been started" }
        Socket(InetAddress.getLoopbackAddress(), port).use { s ->
            s.soTimeout = 5000
            val out = PrintWriter(s.getOutputStream(), true)
            out.println(token)
            out.println(req.toString())
            val line = BufferedReader(InputStreamReader(s.getInputStream())).readLine()
                ?: error("the helper closed the connection")
            val reply = JSONObject(line)
            if (reply.has("error")) error(reply.getString("error"))
            return reply
        }
    }
}
