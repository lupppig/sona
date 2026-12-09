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
    private lateinit var live: LiveRefresh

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
        setContentView(android.widget.ScrollView(this).apply { addView(list) }, LinearLayout.LayoutParams(MATCH_PARENT, WRAP_CONTENT))
        load()
    }

    override fun onStart() {
        super.onStart()
        live = LiveRefresh(am) { load() }
        live.start()
    }

    override fun onStop() {
        live.stop()
        super.onStop()
    }

    override fun onDestroy() {
        worker.shutdown()
        super.onDestroy()
    }

    private fun load() = worker.execute {
        try {
            val reply = HelperClient.call(applicationContext, JSONObject().put("cmd", "players"))
            val apps = AudioApps.find(applicationContext)
            runOnUiThread { show(reply, apps) }
        } catch (e: Exception) {
            Log.e("SonaSpike", "picker couldn't reach the helper", e)
            runOnUiThread { message("Sona's helper isn't running. Start it from the PC with make android-spike.") }
        }
    }

    private fun show(reply: JSONObject, apps: List<String>) {
        list.removeViews(1, list.childCount - 1)
        val all = reply.getJSONArray("players")
        val playing = (0 until all.length()).map { all.getJSONObject(it) }
            .filter { it.getInt("state") == STATE_STARTED && it.getInt("uid") != applicationInfo.uid }
            .groupBy { it.getInt("uid") }
        val outputs = am.getDevices(AudioManager.GET_DEVICES_OUTPUTS).filter { it.type in pickable }
        val saved = AppStore.all(this).mapValues { it.value.output }

        // Apps playing now, by package, and the device each plays on.
        val playingOn = linkedMapOf<String, Int>()
        for ((uid, players) in playing) {
            val pkg = packageManager.getPackagesForUid(uid)?.firstOrNull() ?: continue
            playingOn[pkg] = players.first().getInt("deviceId")
            AudioApps.sawPlaying(this, pkg)
        }
        val others = apps.filter { it !in playingOn }
            .sortedBy { appName(it).lowercase() }

        if (playingOn.isNotEmpty()) section("Playing now")
        for ((pkg, on) in playingOn) appRow(pkg, outputs, saved[pkg], playingOn = on)
        if (others.isNotEmpty()) section("Other apps with sound")
        for (pkg in others) appRow(pkg, outputs, saved[pkg], playingOn = null)
    }

    private fun section(title: String) = list.addView(TextView(this).apply {
        text = title.uppercase()
        textSize = 12f
        setTypeface(Typeface.MONOSPACE, Typeface.BOLD)
        setPadding(0, 28, 0, 0)
    })

    /**
     * One app and its outputs. The marked output is its saved route, or,
     * without one, where it plays now.
     */
    private fun appRow(pkg: String, outputs: List<AudioDeviceInfo>, saved: AppStore.Output?, playingOn: Int?) {
        list.addView(TextView(this).apply {
            text = appName(pkg) + if (saved == null) "  ·  default" else ""
            textSize = 16f
            setTypeface(null, Typeface.BOLD)
            setPadding(0, 16, 0, 0)
        })
        val row = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
        for (d in outputs) {
            val current = saved?.matches(d) ?: (d.id == playingOn)
            row.addView(choice(outputName(d), current) { save(pkg, d, close = playingOn != null) })
        }
        if (saved != null) row.addView(choice("Default", current = false) { save(pkg, null, close = playingOn != null) })
        list.addView(HorizontalScrollView(this).apply { addView(row) })
        list.addView(volumeRow(this, pkg, worker))
    }

    private fun choice(label: String, current: Boolean, action: () -> Unit) = Button(this).apply {
        text = if (current) "● $label" else label
        isAllCaps = false
        setOnClickListener { action() }
    }

    /**
     * Saves pkg's route and sends it to the helper. Choosing for an app
     * that is playing closes the picker, back to that app; choosing ahead
     * for others keeps it open.
     */
    private fun save(pkg: String, device: AudioDeviceInfo?, close: Boolean) = worker.execute {
        try {
            AppStore.route(applicationContext, pkg, device)
            runOnUiThread { if (close) finish() else load() }
        } catch (e: Exception) {
            runOnUiThread { message("Couldn't change it: ${e.message}") }
        }
    }

    private fun message(text: String) {
        list.removeViews(1, list.childCount - 1)
        list.addView(TextView(this).apply { this.text = text; gravity = Gravity.START })
    }

    private fun appName(pkg: String): String {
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
