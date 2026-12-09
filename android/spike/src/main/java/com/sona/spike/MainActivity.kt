package com.sona.spike

import android.app.Activity
import android.content.pm.PackageManager
import android.graphics.Typeface
import android.os.Build
import android.os.Bundle
import android.util.Log
import android.widget.Button
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import io.github.lupppig.sona.SonaRouter
import java.util.concurrent.Executors

private const val TAG = "SonaSpike"

/**
 * The spike's screen, built on the Sona library: whether the helper runs,
 * whether apps play together, the outputs, and every app with its output
 * and volume. It updates itself as outputs and playback change.
 */
class MainActivity : Activity() {
    private lateinit var router: SonaRouter
    private lateinit var list: AppList
    private lateinit var content: LinearLayout
    private val worker = Executors.newSingleThreadExecutor()
    private val changed = Runnable { if (Faders.held == 0) refresh() }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        router = SonaRouter(this)
        list = AppList(this, router, worker) { refresh() }
        content = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(32, 48, 32, 32)
        }
        setContentView(ScrollView(this).apply { addView(content) })
        Log.i(TAG, "Android ${Build.VERSION.RELEASE} (API ${Build.VERSION.SDK_INT}), ${Build.MANUFACTURER} ${Build.MODEL}")
        if (checkSelfPermission(android.Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED) {
            PickerNotification.show(this)
        } else {
            requestPermissions(arrayOf(android.Manifest.permission.POST_NOTIFICATIONS), 1)
        }
    }

    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        if (grantResults.firstOrNull() == PackageManager.PERMISSION_GRANTED) PickerNotification.show(this)
    }

    override fun onStart() {
        super.onStart()
        router.addListener(changed)
        refresh()
    }

    override fun onStop() {
        router.removeListener(changed)
        super.onStop()
    }

    override fun onDestroy() {
        worker.shutdown()
        super.onDestroy()
    }

    private fun refresh(): Unit = worker.execute {
        val running = router.isHelperRunning()
        val apps = if (running) {
            try {
                router.apps()
            } catch (e: Exception) {
                Log.e(TAG, "listing apps failed", e)
                emptyList()
            }
        } else {
            emptyList()
        }
        val outputs = router.outputs()
        runOnUiThread {
            content.removeAllViews()
            heading("Helper")
            if (running) {
                line("Running as the shell user")
                val together = router.appsPlayTogether
                line("Apps play together: ${if (together) "on" else "off (Android pauses one when another starts)"}")
                content.addView(Button(this).apply {
                    text = if (together) "Turn off" else "Let apps play together"
                    isAllCaps = false
                    setOnClickListener { worker.execute { router.appsPlayTogether = !together; runOnUiThread { refresh() } } }
                })
            } else {
                line("Not running. Start it from the PC with make android-spike, or run this in adb shell:")
                line(router.helperCommand, mono = true)
            }
            heading("Outputs")
            for (d in outputs) line("${outputName(d)}  (id ${d.id}, type ${d.type})")
            if (running) list.show(content, apps, outputs)
        }
    }

    private fun heading(text: String) = content.addView(TextView(this).apply {
        this.text = "\n$text"
        textSize = 18f
        setTypeface(null, Typeface.BOLD)
    })

    private fun line(text: String, mono: Boolean = false) = content.addView(TextView(this).apply {
        this.text = text
        if (mono) {
            typeface = Typeface.MONOSPACE
            textSize = 11f
            setTextIsSelectable(true)
        }
    })
}
