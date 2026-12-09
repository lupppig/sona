package com.sona.spike

import android.app.Activity
import android.content.pm.PackageManager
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
import rikka.shizuku.Shizuku

private const val TAG = "SonaSpike"
private const val SHIZUKU_REQUEST = 1

/**
 * One screen: Shizuku's status, the output devices, and each app that is
 * playing, with buttons to move it to a device, set its volume or reset
 * it. Everything it does is logged to logcat under "SonaSpike", for
 * reading with `adb logcat -s SonaSpike`.
 */
class MainActivity : Activity() {
    private lateinit var am: AudioManager
    private lateinit var content: LinearLayout
    private lateinit var log: TextView
    private var shellIdentity = false

    private val binderReceived = Shizuku.OnBinderReceivedListener { runOnUiThread { refresh() } }
    private val binderDead = Shizuku.OnBinderDeadListener {
        shellIdentity = false
        runOnUiThread { refresh() }
    }
    private val permissionResult = Shizuku.OnRequestPermissionResultListener { _, result ->
        note("Shizuku permission ${if (result == PackageManager.PERMISSION_GRANTED) "granted" else "denied"}")
        runOnUiThread { refresh() }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        am = getSystemService(AudioManager::class.java)
        ShellAudio.allowHiddenApis()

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

        Shizuku.addBinderReceivedListenerSticky(binderReceived)
        Shizuku.addBinderDeadListener(binderDead)
        Shizuku.addRequestPermissionResultListener(permissionResult)
        note("Android ${Build.VERSION.RELEASE} (API ${Build.VERSION.SDK_INT}), ${Build.MANUFACTURER} ${Build.MODEL}")
        refresh()
    }

    override fun onDestroy() {
        Shizuku.removeBinderReceivedListener(binderReceived)
        Shizuku.removeBinderDeadListener(binderDead)
        Shizuku.removeRequestPermissionResultListener(permissionResult)
        super.onDestroy()
    }

    private fun refresh() {
        content.removeAllViews()
        if (!shizukuReady()) return
        val devices = am.getDevices(AudioManager.GET_DEVICES_OUTPUTS).filter { it.isSink }
        heading("Outputs")
        for (d in devices) line("${d.id}: ${deviceName(d)}")

        heading("Playing")
        val players = try {
            ShellAudio.players(am)
        } catch (e: Exception) {
            fail("listing players", e)
            return
        }
        if (players.isEmpty()) line("Nothing is playing. Start music in another app, then Refresh.")
        for ((uid, ps) in players.groupBy { it.uid }) {
            val name = packageManager.getPackagesForUid(uid)?.joinToString() ?: "uid $uid"
            val routed = Routes.policies.containsKey(uid)
            line("$name (uid $uid)${if (routed) " · ROUTED" else ""}", bold = true)
            for (p in ps) {
                line("  player pid ${p.pid}, usage ${p.usage}, state ${p.state}, on ${p.device?.let(::deviceName) ?: "?"}")
            }
            row(devices.map { d -> "→ ${short(d)}" to { move(uid, name, d) } })
            row(
                listOf(
                    "Vol 20%" to { volume(ps, name, 0.2f) },
                    "Vol 100%" to { volume(ps, name, 1f) },
                    "Reset route" to { reset(uid, name) },
                ),
            )
        }
    }

    /** Checks Shizuku is running and allowed, and switches to the shell identity. */
    private fun shizukuReady(): Boolean {
        heading("Shizuku")
        if (!Shizuku.pingBinder()) {
            line("Not running. Start it in the Shizuku app (Wireless debugging), then Refresh.")
            return false
        }
        if (Shizuku.isPreV11()) {
            line("Shizuku is too old; update it.")
            return false
        }
        if (Shizuku.checkSelfPermission() != PackageManager.PERMISSION_GRANTED) {
            line("Sona spike isn't allowed to use Shizuku yet.")
            row(listOf("Allow" to { Shizuku.requestPermission(SHIZUKU_REQUEST) }))
            return false
        }
        val uid = Shizuku.getUid()
        line("Running as uid $uid (${if (uid == 0) "root" else if (uid == 2000) "shell" else "?"}), Shizuku API ${Shizuku.getVersion()}")
        if (!shellIdentity) {
            try {
                ShellAudio.useShellIdentity(this)
                am = getSystemService(AudioManager::class.java)
                shellIdentity = true
                note("audio service now called through Shizuku")
            } catch (e: Exception) {
                fail("switching to the shell identity", e)
                return false
            }
        }
        return true
    }

    private fun move(uid: Int, name: String, d: AudioDeviceInfo) {
        try {
            Routes.policies.remove(uid)?.let { ShellAudio.unroute(am, it) }
            Routes.policies[uid] = ShellAudio.route(applicationContext, am, uid, d)
            note("moved $name to ${deviceName(d)}: listen, then Refresh to see where its players are")
        } catch (e: Exception) {
            fail("moving $name", e)
        }
        refresh()
    }

    private fun reset(uid: Int, name: String) {
        val policy = Routes.policies.remove(uid) ?: return note("$name isn't routed")
        try {
            ShellAudio.unroute(am, policy)
            note("reset $name")
        } catch (e: Exception) {
            fail("resetting $name", e)
        }
        refresh()
    }

    private fun volume(ps: List<ShellAudio.Player>, name: String, v: Float) {
        for (p in ps) {
            try {
                ShellAudio.setPlayerVolume(p, v)
                note("set $name player pid ${p.pid} to ${(v * 100).toInt()}%")
            } catch (e: Exception) {
                fail("setting $name's volume", e)
            }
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
        runOnUiThread { log.append("$msg\n") }
    }

    private fun fail(what: String, e: Throwable) {
        // Reflection wraps the real error.
        val cause = generateSequence(e) { it.cause }.last()
        Log.e(TAG, "failed $what", e)
        note("FAILED $what: ${cause.javaClass.simpleName}: ${cause.message}")
    }

    private fun short(d: AudioDeviceInfo) = typeName(d.type)

    private fun deviceName(d: AudioDeviceInfo) = "${typeName(d.type)} \"${d.productName}\"${d.address.takeIf { it.isNotEmpty() }?.let { " $it" } ?: ""}"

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

/** Registered audio policies, by UID. They last as long as this process. */
object Routes {
    val policies = mutableMapOf<Int, Any>()
}
