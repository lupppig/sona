package com.sona.spike

import android.app.Activity
import android.graphics.Typeface
import android.util.Log
import android.widget.Button
import android.widget.HorizontalScrollView
import android.widget.LinearLayout
import android.widget.TextView
import android.widget.Toast
import io.github.lupppig.sona.mobile.App
import io.github.lupppig.sona.mobile.Device
import io.github.lupppig.sona.mobile.Router
import java.util.concurrent.ExecutorService

/**
 * The apps, as both screens show them: those playing now, then the others
 * likely to play, each with a button per output and its volume. The
 * marked output is the app's route, or, without one, where it plays.
 * chosen is called on the main thread once an output is saved.
 */
class AppList(
    private val activity: Activity,
    private val router: Router,
    private val worker: ExecutorService,
    private val chosen: (App) -> Unit,
) {
    fun show(into: LinearLayout, apps: List<App>, devices: List<Device>) {
        val (playing, others) = apps.partition { it.playing }
        if (playing.isNotEmpty()) section(into, "Playing now")
        for (a in playing) app(into, a, devices)
        if (others.isNotEmpty()) section(into, "Other apps with sound")
        for (a in others) app(into, a, devices)
    }

    private fun section(into: LinearLayout, title: String) = into.addView(TextView(activity).apply {
        text = title.uppercase()
        textSize = 12f
        setTypeface(Typeface.MONOSPACE, Typeface.BOLD)
        setPadding(0, 28, 0, 0)
    })

    private fun app(into: LinearLayout, a: App, devices: List<Device>) {
        into.addView(TextView(activity).apply {
            text = a.name + if (a.route.isEmpty()) "  ·  default" else ""
            textSize = 16f
            setTypeface(null, Typeface.BOLD)
            setPadding(0, 16, 0, 0)
        })
        val row = LinearLayout(activity).apply { orientation = LinearLayout.HORIZONTAL }
        for (d in devices) {
            val current = if (a.route.isEmpty()) d.id == a.playingOn else d.id == a.route
            row.addView(button(d.name, current) { choose(a, d.id) })
        }
        if (a.route.isNotEmpty()) row.addView(button("Default", current = false) { choose(a, "") })
        into.addView(HorizontalScrollView(activity).apply { addView(row) })
        into.addView(volumeRow(activity, router, a, worker))
    }

    private fun button(label: String, current: Boolean, action: () -> Unit) = Button(activity).apply {
        text = if (current) "● $label" else label
        isAllCaps = false
        setOnClickListener { action() }
    }

    private fun choose(a: App, device: String) = worker.execute {
        try {
            router.setRoute(a.id, device)
            activity.runOnUiThread { chosen(a) }
        } catch (e: Exception) {
            Log.e("SonaSpike", "routing ${a.id} failed", e)
            activity.runOnUiThread { Toast.makeText(activity, "Couldn't change it: ${e.message}", Toast.LENGTH_LONG).show() }
        }
    }
}

fun io.github.lupppig.sona.mobile.Apps.toList(): List<App> = (0 until len()).map { get(it) }

fun io.github.lupppig.sona.mobile.Devices.toList(): List<Device> = (0 until len()).map { get(it) }
