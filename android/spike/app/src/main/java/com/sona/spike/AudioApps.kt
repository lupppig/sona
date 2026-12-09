package com.sona.spike

import android.content.Context
import android.content.Intent
import android.content.pm.ApplicationInfo
import android.media.AudioDeviceInfo
import android.util.Log
import org.json.JSONArray
import org.json.JSONObject

/**
 * Apps that are likely to play audio, so routes can be chosen before they
 * play: media players (they offer a MediaBrowserService, which Android
 * Auto and headphones' controls use), apps that call themselves music,
 * video or game apps, apps Sona has seen playing, and apps with a saved
 * route. Only apps the user can open are listed.
 */
object AudioApps {
    fun find(context: Context): List<String> {
        val pm = context.packageManager
        val found = linkedSetOf<String>()
        for (r in pm.queryIntentServices(Intent("android.media.browse.MediaBrowserService"), 0)) {
            found += r.serviceInfo.packageName
        }
        for (a in pm.getInstalledApplications(0)) {
            if (a.category == ApplicationInfo.CATEGORY_AUDIO ||
                a.category == ApplicationInfo.CATEGORY_VIDEO ||
                a.category == ApplicationInfo.CATEGORY_GAME
            ) found += a.packageName
        }
        found += seen(context)
        found += AppStore.all(context).keys
        val apps = found.filter { it != context.packageName && pm.getLaunchIntentForPackage(it) != null }
        Log.i("SonaSpike", "apps with sound: ${apps.size} of ${found.size} candidates: $apps")
        return apps
    }

    /** Remembers that pkg played audio, so it is listed from now on. */
    fun sawPlaying(context: Context, pkg: String) {
        val prefs = context.getSharedPreferences("apps", Context.MODE_PRIVATE)
        val seen = prefs.getStringSet("seen", emptySet())!!
        if (pkg !in seen) prefs.edit().putStringSet("seen", seen + pkg).apply()
    }

    private fun seen(context: Context): Set<String> =
        context.getSharedPreferences("apps", Context.MODE_PRIVATE).getStringSet("seen", emptySet())!!
}

/**
 * Each app's settings, as in Sona on Windows: where it plays, its volume
 * and whether it is muted. Saved by package, set ahead for apps that
 * aren't playing, and sent to the helper whenever they change and
 * whenever it starts; the helper applies them to every player the app
 * creates.
 */
object AppStore {
    /** An output, by type and address, which stay the same when a Bluetooth device reconnects. */
    data class Output(val type: Int, val address: String) {
        fun matches(d: AudioDeviceInfo) = d.type == type && d.address == address
    }

    /**
     * volume is the fader's position in [0, 1]; what the player gets is
     * [gain] of it, so the fader feels even, as volume knobs do.
     */
    data class Settings(val output: Output? = null, val volume: Float = 1f, val muted: Boolean = false) {
        val isDefault get() = output == null && volume == 1f && !muted
    }

    /** The player gain for a fader position: a square law, about -12 dB at half way. */
    fun gain(position: Float): Float = position * position

    fun all(context: Context): Map<String, Settings> {
        val json = JSONObject(prefs(context).getString("apps", "{}")!!)
        return json.keys().asSequence().associateWith {
            val o = json.getJSONObject(it)
            Settings(
                output = o.optJSONObject("output")?.let { out -> Output(out.getInt("type"), out.getString("address")) },
                volume = o.optDouble("volume", 1.0).toFloat(),
                muted = o.optBoolean("muted"),
            )
        }
    }

    fun get(context: Context, pkg: String) = all(context)[pkg] ?: Settings()

    /**
     * Changes pkg's settings, saves them and sends all apps' settings to
     * the helper. Blocks: call off the main thread.
     */
    @Synchronized
    fun update(context: Context, pkg: String, change: (Settings) -> Settings) {
        val json = JSONObject(prefs(context).getString("apps", "{}")!!)
        val s = change(get(context, pkg))
        if (s.isDefault) {
            json.remove(pkg)
        } else {
            json.put(pkg, JSONObject().apply {
                s.output?.let { put("output", JSONObject().put("type", it.type).put("address", it.address)) }
                put("volume", s.volume.toDouble())
                put("muted", s.muted)
            })
        }
        prefs(context).edit().putString("apps", json.toString()).commit()
        push(context)
    }

    /** Saves pkg's output, or none for Android's choice. */
    fun route(context: Context, pkg: String, device: AudioDeviceInfo?) =
        update(context, pkg) { it.copy(output = device?.let { d -> Output(d.type, d.address) }) }

    /** Sends every app's settings to the helper, by UID. */
    fun push(context: Context) {
        val apps = JSONArray()
        for ((pkg, s) in all(context)) {
            val uid = try {
                context.packageManager.getApplicationInfo(pkg, 0).uid
            } catch (_: Exception) {
                continue // uninstalled
            }
            apps.put(JSONObject().apply {
                put("uid", uid)
                s.output?.let { put("output", JSONObject().put("type", it.type).put("address", it.address)) }
                put("volume", gain(s.volume).toDouble())
                put("muted", s.muted)
            })
        }
        HelperClient.call(context, JSONObject().put("cmd", "set-apps").put("apps", apps))
        Log.i("SonaSpike", "sent ${apps.length()} apps' settings to the helper")
    }

    private fun prefs(context: Context) = context.getSharedPreferences("apps-settings", Context.MODE_PRIVATE)
}
