package com.sona.spike

import android.app.Activity
import android.graphics.Typeface
import android.media.AudioDeviceInfo
import android.media.AudioManager
import android.os.Build
import android.os.Bundle
import android.util.Log
import android.view.ViewGroup.LayoutParams.MATCH_PARENT
import android.view.ViewGroup.LayoutParams.WRAP_CONTENT
import android.widget.Button
import android.widget.HorizontalScrollView
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import org.json.JSONObject
import java.util.concurrent.Executors

private const val TAG = "SonaSpike"

/**
 * One screen: the helper's status, the output devices, and each app that
 * is playing, with buttons to move it to a device, set its volume or
 * reset it. Everything is logged under "SonaSpike" (adb logcat -s
 * SonaSpike SonaHelper).
 */
class MainActivity : Activity() {
    private lateinit var am: AudioManager
    private lateinit var content: LinearLayout
    private lateinit var log: TextView
    private val worker = Executors.newSingleThreadExecutor()
    private lateinit var live: LiveRefresh

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        am = getSystemService(AudioManager::class.java)
        content = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        log = TextView(this).apply { typeface = Typeface.MONOSPACE; textSize = 11f }
        val root = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(32, 48, 32, 32)
            addView(Button(context).apply { text = "Refresh"; setOnClickListener { refresh() } })
            addView(content)
            addView(TextView(context).apply { text = "\nLog"; setTypeface(null, Typeface.BOLD) })
            addView(log)
        }
        setContentView(ScrollView(this).apply { addView(root) })
        HelperClient.onChange = { runOnUiThread { note("helper announced itself"); refresh() } }
        note("Android ${Build.VERSION.RELEASE} (API ${Build.VERSION.SDK_INT}), ${Build.MANUFACTURER} ${Build.MODEL}")
        if (checkSelfPermission(android.Manifest.permission.POST_NOTIFICATIONS) == android.content.pm.PackageManager.PERMISSION_GRANTED) {
            PickerNotification.show(this)
        } else {
            requestPermissions(arrayOf(android.Manifest.permission.POST_NOTIFICATIONS), 1)
        }
        refresh()
    }

    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        if (grantResults.firstOrNull() == android.content.pm.PackageManager.PERMISSION_GRANTED) PickerNotification.show(this)
    }

    override fun onStart() {
        super.onStart()
        live = LiveRefresh(am) { refresh() }
        live.start()
    }

    override fun onStop() {
        live.stop()
        super.onStop()
    }

    override fun onDestroy() {
        HelperClient.onChange = null
        worker.shutdown()
        super.onDestroy()
    }

    /** Runs a helper request off the main thread, then shows the result. */
    private fun request(what: String, req: JSONObject, then: (JSONObject) -> Unit = { refresh() }) {
        worker.execute {
            try {
                val reply = HelperClient.call(applicationContext, req)
                runOnUiThread { then(reply) }
            } catch (e: Exception) {
                Log.e(TAG, "failed $what", e)
                runOnUiThread { note("FAILED $what: ${e.message}"); if (what == "reading the helper's status") showNoHelper() }
            }
        }
    }

    private var sharedFocus = false

    private fun refresh() {
        request("reading the helper's status", JSONObject().put("cmd", "status")) { st ->
            sharedFocus = st.getBoolean("sharedFocus")
            request("listing players", JSONObject().put("cmd", "players")) { show(it) }
        }
    }

    private fun showNoHelper() {
        content.removeAllViews()
        heading("Helper")
        line("Not running. Start it from the PC with: make android-spike")
        heading("Outputs")
        for (d in am.getDevices(AudioManager.GET_DEVICES_OUTPUTS).filter { it.isSink }) line("${d.id}: ${deviceName(d)}")
    }

    private fun show(reply: JSONObject) {
        content.removeAllViews()
        heading("Helper")
        line("Running as the shell user")
        line("Apps play together: ${if (sharedFocus) "ON" else "off (Android pauses one when another starts)"}")
        row(listOf((if (sharedFocus) "Turn off" else "Let apps play together") to {
            request("switching shared focus", JSONObject().put("cmd", "share-focus").put("on", !sharedFocus)) {
                note("apps play together: ${!sharedFocus}")
                refresh()
            }
        }))
        val devices = am.getDevices(AudioManager.GET_DEVICES_OUTPUTS).filter { it.isSink }
        heading("Outputs")
        for (d in devices) line("${d.id}: ${deviceName(d)}")

        heading("Playing")
        val all = reply.getJSONArray("players")
        // Apps with a player that is playing (state 2, PLAYER_STATE_STARTED);
        // idle players, such as the system's sound effects, are left out.
        val playingUids = (0 until all.length()).map { all.getJSONObject(it) }
            .filter { it.getInt("state") == 2 }.map { it.getInt("uid") }.toSet()
        val players = (0 until all.length()).map { all.getJSONObject(it) }.filter { it.getInt("uid") in playingUids }
        if (players.isEmpty()) line("Nothing is playing.")
        for ((uid, ps) in players.groupBy { it.getInt("uid") }) {
            val name = packageManager.getPackagesForUid(uid)?.firstOrNull()?.let(::label) ?: "uid $uid"
            val routed = ps.any { it.getBoolean("routed") }
            line("$name (uid $uid)${if (routed) " · ROUTED" else ""}", bold = true)
            for (p in ps) {
                val on = devices.firstOrNull { it.id == p.getInt("deviceId") }?.let(::deviceName) ?: "device ${p.getInt("deviceId")}"
                line("  player pid ${p.getInt("pid")}, usage ${p.getInt("usage")}, state ${p.getInt("state")}, on $on")
            }
            row(devices.map { d ->
                "→ ${typeName(d.type)}" to {
                    saveRoute("moving $name", uid, d) {
                        note("moved $name to ${deviceName(d)}: listen, then Refresh to see where its players are")
                    }
                }
            })
            row(
                listOf(
                    "Vol 20%" to { volume(uid, name, 0.2) },
                    "Vol 100%" to { volume(uid, name, 1.0) },
                    "Reset route" to {
                        saveRoute("resetting $name", uid, null) { note("reset $name") }
                    },
                ),
            )
        }

        // Apps that aren't playing, so their output can be chosen ahead.
        val playingPkgs = players.mapNotNull { packageManager.getPackagesForUid(it.getInt("uid"))?.firstOrNull() }.toSet()
        worker.execute {
            val apps = AudioApps.find(applicationContext).filter { it !in playingPkgs }
            runOnUiThread { showOthers(apps, devices) }
        }
    }

    private fun showOthers(apps: List<String>, devices: List<AudioDeviceInfo>) {
        if (apps.isEmpty()) return
        heading("Other apps with sound")
        val saved = RouteStore.all(this)
        for (pkg in apps.sortedBy { label(it).lowercase() }) {
            val route = saved[pkg]
            line("${label(pkg)}  ·  ${devices.firstOrNull { route?.matches(it) == true }?.let(::deviceName) ?: "default"}", bold = true)
            val choices = devices.map { d ->
                "→ ${typeName(d.type)}" to {
                    saveRouteFor("routing ${label(pkg)}", pkg, d) { note("${label(pkg)} will play on ${deviceName(d)}") }
                }
            }
            row(if (route == null) choices else choices + ("Default" to { saveRouteFor("resetting ${label(pkg)}", pkg, null) { note("reset ${label(pkg)}") } }))
        }
    }

    private fun label(pkg: String) = try {
        packageManager.getApplicationLabel(packageManager.getApplicationInfo(pkg, 0)).toString()
    } catch (_: Exception) {
        pkg
    }

    private fun saveRouteFor(what: String, pkg: String, d: AudioDeviceInfo?, then: () -> Unit) = worker.execute {
        try {
            RouteStore.choose(applicationContext, pkg, d)
            runOnUiThread { then(); refresh() }
        } catch (e: Exception) {
            Log.e(TAG, "failed $what", e)
            runOnUiThread { note("FAILED $what: ${e.message}") }
        }
    }

    /** Saves uid's app's route (null for none) and sends it to the helper. */
    private fun saveRoute(what: String, uid: Int, d: AudioDeviceInfo?, then: () -> Unit) {
        val pkg = packageManager.getPackagesForUid(uid)?.firstOrNull() ?: return note("FAILED $what: no package for uid $uid")
        worker.execute {
            try {
                RouteStore.choose(applicationContext, pkg, d)
                runOnUiThread { then(); refresh() }
            } catch (e: Exception) {
                Log.e(TAG, "failed $what", e)
                runOnUiThread { note("FAILED $what: ${e.message}") }
            }
        }
    }

    private fun volume(uid: Int, name: String, v: Double) {
        request("setting $name's volume", JSONObject().put("cmd", "volume").put("uid", uid).put("volume", v)) {
            note("set $name to ${(v * 100).toInt()}% on ${it.getInt("players")} players")
        }
    }

    // --- Views and logging ------------------------------------------------

    private fun heading(text: String) = content.addView(TextView(this).apply {
        this.text = "\n$text"
        textSize = 18f
        setTypeface(null, Typeface.BOLD)
    })

    private fun line(text: String, bold: Boolean = false) = content.addView(TextView(this).apply {
        this.text = text
        if (bold) setTypeface(null, Typeface.BOLD)
    })

    private fun row(buttons: List<Pair<String, () -> Unit>>) {
        val r = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
        for ((label, action) in buttons) {
            r.addView(Button(this).apply {
                text = label
                isAllCaps = false
                setOnClickListener { action() }
            }, LinearLayout.LayoutParams(WRAP_CONTENT, WRAP_CONTENT))
        }
        content.addView(HorizontalScrollView(this).apply { addView(r) }, LinearLayout.LayoutParams(MATCH_PARENT, WRAP_CONTENT))
    }

    private fun note(msg: String) {
        Log.i(TAG, msg)
        log.append("$msg\n")
    }

    private fun deviceName(d: AudioDeviceInfo) =
        "${typeName(d.type)} \"${d.productName}\"${d.address.takeIf { it.isNotEmpty() }?.let { " $it" } ?: ""}"

    private fun typeName(t: Int) = when (t) {
        AudioDeviceInfo.TYPE_BUILTIN_SPEAKER -> "Speaker"
        AudioDeviceInfo.TYPE_BUILTIN_EARPIECE -> "Earpiece"
        AudioDeviceInfo.TYPE_WIRED_HEADSET -> "Wired headset"
        AudioDeviceInfo.TYPE_WIRED_HEADPHONES -> "Wired headphones"
        AudioDeviceInfo.TYPE_BLUETOOTH_A2DP -> "Bluetooth"
        AudioDeviceInfo.TYPE_BLUETOOTH_SCO -> "Bluetooth (call)"
        AudioDeviceInfo.TYPE_BLE_HEADSET -> "BLE headset"
        AudioDeviceInfo.TYPE_BLE_SPEAKER -> "BLE speaker"
        AudioDeviceInfo.TYPE_USB_DEVICE -> "USB"
        AudioDeviceInfo.TYPE_USB_HEADSET -> "USB headset"
        AudioDeviceInfo.TYPE_HDMI -> "HDMI"
        AudioDeviceInfo.TYPE_REMOTE_SUBMIX -> "Remote submix"
        AudioDeviceInfo.TYPE_TELEPHONY -> "Telephony"
        else -> "Type $t"
    }
}
