package io.github.lupppig.sona

import android.content.Context
import io.github.lupppig.sona.mobile.Mobile
import io.github.lupppig.sona.mobile.Router
import java.io.File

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

    internal fun dir(context: Context): String = File(context.filesDir, "sona").path

    /** The adb shell command that starts this app's helper; needed after each reboot. */
    @JvmStatic
    fun helperCommand(context: Context): String = Mobile.helperCommand(context.packageName)
}
