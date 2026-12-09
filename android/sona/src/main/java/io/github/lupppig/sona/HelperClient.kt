package io.github.lupppig.sona

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.util.Log
import org.json.JSONObject
import java.io.BufferedReader
import java.io.IOException
import java.io.InputStreamReader
import java.io.PrintWriter
import java.net.InetAddress
import java.net.Socket
import kotlin.concurrent.thread

internal const val TAG = "Sona"
internal const val HELPER_STARTED = "io.github.lupppig.sona.HELPER_STARTED"

/** What the app keeps: settings by package, shared focus, and where the helper is. */
internal class Store(context: Context) {
    private val prefs = context.getSharedPreferences("io.github.lupppig.sona", Context.MODE_PRIVATE)

    fun settings(): Map<String, AppSettings> = Protocol.decode(prefs.getString("apps", "{}")!!)

    fun update(pkg: String, change: (AppSettings) -> AppSettings) = synchronized(lock) {
        val all = settings().toMutableMap()
        all[pkg] = change(all[pkg] ?: AppSettings())
        prefs.edit().putString("apps", Protocol.encode(all)).apply()
    }

    var playTogether: Boolean
        get() = prefs.getBoolean("playTogether", false)
        set(on) = prefs.edit().putBoolean("playTogether", on).apply()

    /** Apps seen playing, listed from then on. */
    fun seen(): Set<String> = prefs.getStringSet("seen", emptySet())!!

    fun sawPlaying(pkg: String) = synchronized(lock) {
        val seen = seen()
        if (pkg !in seen) prefs.edit().putStringSet("seen", seen + pkg).apply()
    }

    var helper: Pair<Int, String>?
        get() {
            val port = prefs.getInt("port", 0)
            val token = prefs.getString("token", null)
            return if (port == 0 || token == null) null else port to token
        }
        set(h) = prefs.edit().putInt("port", h?.first ?: 0).putString("token", h?.second).apply()

    private companion object {
        val lock = Any()
    }
}

/** The app's side of the connection. Blocks: call off the main thread. */
internal object HelperClient {
    fun call(context: Context, req: JSONObject): JSONObject {
        val (port, token) = Store(context).helper ?: throw HelperNotRunningException()
        val line = try {
            Socket(InetAddress.getLoopbackAddress(), port).use { s ->
                s.soTimeout = 5000
                val out = PrintWriter(s.getOutputStream(), true)
                out.println(token)
                out.println(req.toString())
                BufferedReader(InputStreamReader(s.getInputStream())).readLine()
            }
        } catch (e: IOException) {
            // The port is from a helper that has since exited, for example
            // before the phone restarted.
            throw HelperNotRunningException(e)
        } ?: throw HelperNotRunningException()
        val reply = JSONObject(line)
        if (reply.has("error")) throw SonaException("the helper refused ${req.getString("cmd")}: ${reply.getString("error")}")
        return reply
    }

    /**
     * Sends the saved state to the helper, if it is running. Pushes are
     * serialized, so the helper applies them in the order they were made.
     */
    @Synchronized
    fun push(context: Context) {
        val store = Store(context)
        val pm = context.packageManager
        val byUid = mutableMapOf<Int, AppSettings>()
        for ((pkg, s) in store.settings()) {
            val uid = try {
                pm.getApplicationInfo(pkg, 0).uid
            } catch (_: Exception) {
                continue // uninstalled
            }
            byUid[uid] = s
        }
        try {
            call(context, Protocol.applyRequest(byUid, store.playTogether))
        } catch (_: HelperNotRunningException) {
            // Saved: sent when the helper starts.
        }
    }
}

/** Receives the helper's port and token when it starts, and sends it the saved state. */
internal class HelperReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != HELPER_STARTED) return
        val token = intent.getStringExtra("token") ?: return
        val app = context.applicationContext
        Store(app).helper = intent.getIntExtra("port", 0) to token
        val pending = goAsync()
        thread(name = "sona-push") {
            try {
                HelperClient.push(app)
            } catch (e: Exception) {
                Log.e(TAG, "sending the saved settings to the helper failed", e)
            } finally {
                pending.finish()
                Changes.soon()
            }
        }
    }
}
