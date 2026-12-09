package io.github.lupppig.sona.helper

import android.os.Build
import android.os.Handler
import android.os.Looper
import android.util.Log
import io.github.lupppig.sona.HELPER_STARTED
import io.github.lupppig.sona.Protocol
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
import kotlin.system.exitProcess

private const val TAG = "SonaHelper"

/**
 * Sona's privileged helper. It runs as the shell user, started from the
 * host app's own APK (SonaRouter.helperCommand):
 *
 *     CLASSPATH=<apk> app_process /system/bin io.github.lupppig.sona.helper.HelperMain <package>
 *
 * It listens on a loopback port and accepts only clients that present a
 * random token, which it gives the app with a broadcast only the shell
 * user and the system may send. It keeps no settings: the app sends them
 * whenever they change and when the helper announces itself.
 */
object HelperMain {
    /** The shared-focus policy while it is on; only touched on the main looper. */
    private var focusPolicy: Any? = null

    @JvmStatic
    fun main(args: Array<String>) {
        val app = args.singleOrNull() ?: run {
            System.err.println("usage: app_process /system/bin ${HelperMain::class.java.name} <app package>")
            exitProcess(2)
        }
        Looper.prepareMainLooper()
        val main = Handler(Looper.getMainLooper())
        val audio = ShellAudio(ShellAudio.shellContext())
        val token = ByteArray(24).also { SecureRandom().nextBytes(it) }.joinToString("") { "%02x".format(it) }
        audio.followDevices(main)
        audio.followPlayers(main)
        val server = ServerSocket(0, 8, InetAddress.getLoopbackAddress())
        log("helper for $app started as uid ${android.os.Process.myUid()} on port ${server.localPort}")

        thread(name = "accept") {
            while (true) {
                val s = server.accept()
                thread(name = "client") { serve(s, token, audio, main) }
            }
        }
        announce(app, server.localPort, token)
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
            Log.e(TAG, "request ${req.optString("cmd")} failed", e)
            JSONObject().put("error", "${cause.javaClass.simpleName}: ${cause.message}")
        }
        out.println(reply.toString())
    }

    private fun handle(req: JSONObject, audio: ShellAudio): JSONObject {
        val version = req.optInt("protocol")
        check(version == Protocol.VERSION) {
            "this helper speaks protocol ${Protocol.VERSION}, not $version: it was started from another version of the app; start it again"
        }
        val reply = JSONObject()
        when (val cmd = req.getString("cmd")) {
            "hello" -> reply.put("uid", android.os.Process.myUid()).put("sdk", Build.VERSION.SDK_INT)
            "players" -> reply.put("players", JSONArray(audio.players().map {
                JSONObject().put("uid", it.uid).put("state", it.state).put("deviceId", it.deviceId)
            }))
            "apply" -> {
                val state = Protocol.parseApply(req)
                audio.setRoutes(state.routes.associate { it.uid to it.output })
                audio.setVolumes(state.gains)
                playTogether(audio, state.playTogether)
                log("applied ${state.routes.size} routes and ${state.gains.size} volumes; apps play together: ${state.playTogether}")
            }
            else -> error("unknown command $cmd")
        }
        return reply.put("ok", true)
    }

    private fun playTogether(audio: ShellAudio, on: Boolean) {
        if (on && focusPolicy == null) focusPolicy = SharedFocus.register(audio.context, audio.am)
        if (!on) {
            focusPolicy?.let { SharedFocus.unregister(audio.am, it) }
            focusPolicy = null
        }
    }

    /** Tells the app where the helper listens, and its token. */
    private fun announce(app: String, port: Int, token: String) {
        val p = ProcessBuilder(
            "am", "broadcast", "--user", "0", "-a", HELPER_STARTED,
            "-n", "$app/io.github.lupppig.sona.HelperReceiver", "--ei", "port", "$port", "--es", "token", token,
        ).redirectErrorStream(true).start()
        val out = p.inputStream.bufferedReader().readText()
        log("announced to $app: ${out.trim().lines().lastOrNull()}")
    }

    private fun log(msg: String) {
        Log.i(TAG, msg)
        println(msg)
    }
}
