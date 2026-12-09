package com.sona.spike

import android.app.Activity
import android.content.pm.PackageManager
import android.graphics.Typeface
import android.media.AudioDeviceInfo
import android.media.AudioManager
import android.os.Bundle
import android.util.Log
import android.view.Gravity
import android.view.ViewGroup.LayoutParams.MATCH_PARENT
import android.view.ViewGroup.LayoutParams.WRAP_CONTENT
import android.widget.Button
import android.widget.HorizontalScrollView
import android.widget.LinearLayout
import android.widget.TextView
import org.json.JSONObject
import java.util.concurrent.Executors

/**
 * The output picker, opened from the Quick Settings tile or the
 * notification. It is a dialog over whatever is on screen, so the app
 * the user is in (YouTube, which stops playing when it is hidden) stays
 * visible and keeps playing. It lists the apps that are playing, each
 * with a button per output, and closes once one is picked.
 */
class PickerActivity : Activity() {
    private lateinit var am: AudioManager
    private lateinit var list: LinearLayout
    private val worker = Executors.newSingleThreadExecutor()

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        am = getSystemService(AudioManager::class.java)
        list = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(40, 32, 40, 24)
        }
        list.addView(TextView(this).apply {
            text = "Where should it play?"
            textSize = 18f
            setTypeface(null, Typeface.BOLD)
        })
        list.addView(TextView(this).apply { text = "Loading…" })
        setContentView(list, LinearLayout.LayoutParams(MATCH_PARENT, WRAP_CONTENT))
        load()
    }

    override fun onDestroy() {
        worker.shutdown()
        super.onDestroy()
    }

    private fun load() = worker.execute {
        try {
            val reply = HelperClient.call(applicationContext, JSONObject().put("cmd", "players"))
            runOnUiThread { show(reply) }
        } catch (e: Exception) {
            Log.e("SonaSpike", "picker couldn't reach the helper", e)
            runOnUiThread { message("Sona's helper isn't running. Start it from the PC with make android-spike.") }
        }
    }

    private fun show(reply: JSONObject) {
        list.removeViews(1, list.childCount - 1)
        val all = reply.getJSONArray("players")
        val playing = (0 until all.length()).map { all.getJSONObject(it) }
            .filter { it.getInt("state") == STATE_STARTED && it.getInt("uid") != applicationInfo.uid }
            .groupBy { it.getInt("uid") }
        if (playing.isEmpty()) return message("Nothing is playing.")
        val outputs = am.getDevices(AudioManager.GET_DEVICES_OUTPUTS).filter { it.type in pickable }
        for ((uid, players) in playing) {
            val on = players.first().getInt("deviceId")
            val routed = players.any { it.getBoolean("routed") }
            list.addView(TextView(this).apply {
                text = appName(uid)
                textSize = 16f
                setTypeface(null, Typeface.BOLD)
                setPadding(0, 24, 0, 4)
            })
            val row = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
            for (d in outputs) {
                row.addView(choice(outputName(d), current = d.id == on) {
                    send(JSONObject().put("cmd", "route").put("uid", uid).put("deviceId", d.id))
                })
            }
            if (routed) row.addView(choice("Default", current = false) {
                send(JSONObject().put("cmd", "reset").put("uid", uid))
            })
            list.addView(HorizontalScrollView(this).apply { addView(row) })
        }
    }

    private fun choice(label: String, current: Boolean, action: () -> Unit) = Button(this).apply {
        text = if (current) "● $label" else label
        isAllCaps = false
        setOnClickListener { action() }
    }

    private fun send(req: JSONObject) = worker.execute {
        try {
            HelperClient.call(applicationContext, req)
            runOnUiThread { finish() }
        } catch (e: Exception) {
            runOnUiThread { message("Couldn't change it: ${e.message}") }
        }
    }

    private fun message(text: String) {
        list.removeViews(1, list.childCount - 1)
        list.addView(TextView(this).apply { this.text = text; gravity = Gravity.START })
    }

    private fun appName(uid: Int): String {
        val pkg = packageManager.getPackagesForUid(uid)?.firstOrNull() ?: return "App $uid"
        return try {
            packageManager.getApplicationLabel(packageManager.getApplicationInfo(pkg, 0)).toString()
        } catch (_: PackageManager.NameNotFoundException) {
            pkg
        }
    }

    private fun outputName(d: AudioDeviceInfo) = when (d.type) {
        AudioDeviceInfo.TYPE_BUILTIN_SPEAKER -> "Speaker"
        AudioDeviceInfo.TYPE_BUILTIN_EARPIECE -> "Earpiece"
        AudioDeviceInfo.TYPE_WIRED_HEADSET, AudioDeviceInfo.TYPE_WIRED_HEADPHONES -> "Earphones"
        AudioDeviceInfo.TYPE_USB_HEADSET, AudioDeviceInfo.TYPE_USB_DEVICE -> "USB"
        else -> d.productName.toString() // Bluetooth devices by their name
    }

    companion object {
        private const val STATE_STARTED = 2 // AudioPlaybackConfiguration.PLAYER_STATE_STARTED
        /** Outputs worth offering; not telephony or other internal ones. */
        private val pickable = setOf(
            AudioDeviceInfo.TYPE_BUILTIN_SPEAKER,
            AudioDeviceInfo.TYPE_BUILTIN_EARPIECE,
            AudioDeviceInfo.TYPE_WIRED_HEADSET,
            AudioDeviceInfo.TYPE_WIRED_HEADPHONES,
            AudioDeviceInfo.TYPE_BLUETOOTH_A2DP,
            AudioDeviceInfo.TYPE_BLE_HEADSET,
            AudioDeviceInfo.TYPE_BLE_SPEAKER,
            AudioDeviceInfo.TYPE_USB_HEADSET,
            AudioDeviceInfo.TYPE_USB_DEVICE,
            AudioDeviceInfo.TYPE_HDMI,
        )
    }
}
