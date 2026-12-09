package io.github.lupppig.sona

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.util.Log
import io.github.lupppig.sona.helper.HELPER_STARTED
import io.github.lupppig.sona.mobile.Mobile
import io.github.lupppig.sona.mobile.Router
import java.io.File
import kotlin.concurrent.thread

/**
 * Sona for Android apps. The router itself is Go (platform/android),
 * reached through its gomobile binding, io.github.lupppig.sona.mobile;
 * this connects it to the app.
 */
object Sona {
    /**
     * A router for this app, keeping its settings in the app's files.
     * Its methods block for up to a few seconds: call them off the main
     * thread.
     */
    @JvmStatic
    fun router(context: Context): Router = Mobile.newRouter(dir(context), context.packageName)

    /** The adb shell command that starts this app's helper; needed after each reboot. */
    @JvmStatic
    fun helperCommand(context: Context): String = Mobile.helperCommand(context.packageName)

    internal fun dir(context: Context) = File(context.filesDir, "sona").path
}

/**
 * Receives the helper's port and token when it starts, from a broadcast
 * only the shell user and the system may send, and has the router send it
 * the saved settings.
 */
internal class HelperReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != HELPER_STARTED) return
        val token = intent.getStringExtra("token") ?: return
        val port = intent.getIntExtra("port", 0)
        val app = context.applicationContext
        val pending = goAsync()
        thread(name = "sona-helper-started") {
            try {
                Mobile.helperStarted(Sona.dir(app), app.packageName, port.toLong(), token)
            } catch (e: Exception) {
                Log.e("Sona", "sending the settings to the helper failed", e)
            } finally {
                pending.finish()
            }
        }
    }
}
