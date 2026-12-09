package com.sona.spike

import android.app.Activity
import android.graphics.Typeface
import android.media.AudioDeviceInfo
import android.util.Log
import android.widget.Button
import android.widget.HorizontalScrollView
import android.widget.LinearLayout
import android.widget.TextView
import android.widget.Toast
import io.github.lupppig.sona.App
import io.github.lupppig.sona.SonaRouter
import java.util.concurrent.ExecutorService

/**
 * The apps, as both screens show them: those playing now, then the others
 * likely to play, each with a button per output and its volume. The
 * marked output is the app's saved one, or, without one, where it plays.
 * chosen is called on the main thread once an output is saved.
 */
class AppList(
    private val activity: Activity,
    private val router: SonaRouter,
    private val worker: ExecutorService,
    private val chosen: (App) -> Unit,
) {
    fun show(into: LinearLayout, apps: List<App>, outputs: List<AudioDeviceInfo>) {
        val (playing, others) = apps.partition { it.playing }
        if (playing.isNotEmpty()) section(into, "Playing now")
        for (a in playing) app(into, a, outputs)
        if (others.isNotEmpty()) section(into, "Other apps with sound")
        for (a in others) app(into, a, outputs)
    }

    private fun section(into: LinearLayout, title: String) = into.addView(TextView(activity).apply {
        text = title.uppercase()
        textSize = 12f
        setTypeface(Typeface.MONOSPACE, Typeface.BOLD)
        setPadding(0, 28, 0, 0)
    })

    private fun app(into: LinearLayout, a: App, outputs: List<AudioDeviceInfo>) {
        val saved = a.settings.output
        into.addView(TextView(activity).apply {
            text = a.label + if (saved == null) "  ·  default" else ""
            textSize = 16f
            setTypeface(null, Typeface.BOLD)
            setPadding(0, 16, 0, 0)
        })
        val row = LinearLayout(activity).apply { orientation = LinearLayout.HORIZONTAL }
        for (d in outputs) {
            val current = saved?.matches(d) ?: (d.id == a.playingOn)
            row.addView(button(outputName(d), current) { choose(a, d) })
        }
        if (saved != null) row.addView(button("Default", current = false) { choose(a, null) })
        into.addView(HorizontalScrollView(activity).apply { addView(row) })
        into.addView(volumeRow(activity, router, a, worker))
    }

    private fun button(label: String, current: Boolean, action: () -> Unit) = Button(activity).apply {
        text = if (current) "● $label" else label
        isAllCaps = false
        setOnClickListener { action() }
    }

    private fun choose(a: App, d: AudioDeviceInfo?) = worker.execute {
        try {
            router.setOutput(a.packageName, d)
            activity.runOnUiThread { chosen(a) }
        } catch (e: Exception) {
            Log.e("SonaSpike", "routing ${a.packageName} failed", e)
            activity.runOnUiThread { Toast.makeText(activity, "Couldn't change it: ${e.message}", Toast.LENGTH_LONG).show() }
        }
    }
}

fun outputName(d: AudioDeviceInfo): String = when (d.type) {
    AudioDeviceInfo.TYPE_BUILTIN_SPEAKER -> "Speaker"
    AudioDeviceInfo.TYPE_BUILTIN_EARPIECE -> "Earpiece"
    AudioDeviceInfo.TYPE_WIRED_HEADSET, AudioDeviceInfo.TYPE_WIRED_HEADPHONES -> "Earphones"
    AudioDeviceInfo.TYPE_USB_HEADSET, AudioDeviceInfo.TYPE_USB_DEVICE -> "USB"
    else -> d.productName.toString() // Bluetooth devices by their name
}
