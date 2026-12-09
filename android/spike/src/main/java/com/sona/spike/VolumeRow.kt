package com.sona.spike

import android.app.Activity
import android.graphics.Color
import android.os.Handler
import android.os.Looper
import android.util.Log
import android.view.Gravity
import android.view.View
import android.widget.Button
import android.widget.LinearLayout
import android.widget.SeekBar
import android.widget.TextView
import io.github.lupppig.sona.App
import io.github.lupppig.sona.SonaRouter
import java.util.concurrent.ExecutorService

/**
 * An app's volume: a mute key, a fader and its value, as on Sona for
 * Windows. Changes are saved and sent to the helper as the fader moves,
 * at most every 80 ms, and the last position is always sent.
 */
fun volumeRow(activity: Activity, router: SonaRouter, app: App, worker: ExecutorService): View {
    val pkg = app.packageName
    val start = app.settings
    var muted = start.muted
    val handler = Handler(Looper.getMainLooper())
    var pending: Float? = null

    val value = TextView(activity).apply {
        text = percent(start.volume)
        minWidth = 120
        gravity = Gravity.END
    }
    val mute = Button(activity).apply { isAllCaps = false }
    fun showMute() {
        mute.text = "M"
        mute.setTextColor(if (muted) Color.RED else Color.GRAY)
        mute.contentDescription = if (muted) "Unmute" else "Mute"
    }
    showMute()

    fun save(change: SonaRouter.() -> Unit) = worker.execute {
        try {
            router.change()
        } catch (e: Exception) {
            Log.e("SonaSpike", "saving $pkg's volume failed", e)
        }
    }
    val send = Runnable {
        pending?.let { v -> save { setVolume(pkg, v) } }
        pending = null
    }

    mute.setOnClickListener {
        muted = !muted
        showMute()
        save { setMuted(pkg, muted) }
    }
    val fader = SeekBar(activity).apply {
        max = 100
        progress = (start.volume * 100).toInt()
        setOnSeekBarChangeListener(object : SeekBar.OnSeekBarChangeListener {
            override fun onProgressChanged(bar: SeekBar, progress: Int, fromUser: Boolean) {
                if (!fromUser) return
                val v = progress / 100f
                value.text = percent(v)
                if (pending == null) handler.postDelayed(send, 80)
                pending = v
            }
            override fun onStartTrackingTouch(bar: SeekBar) {
                Faders.held++
            }
            override fun onStopTrackingTouch(bar: SeekBar) {
                Faders.held--
                handler.removeCallbacks(send)
                send.run()
            }
        })
    }
    return LinearLayout(activity).apply {
        orientation = LinearLayout.HORIZONTAL
        gravity = Gravity.CENTER_VERTICAL
        addView(mute, LinearLayout.LayoutParams(LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT))
        addView(fader, LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f))
        addView(value)
    }
}

/** How many faders are being dragged; screens don't rebuild meanwhile. */
object Faders {
    var held = 0
}

private fun percent(v: Float) = "${(v * 100).toInt()}%"
