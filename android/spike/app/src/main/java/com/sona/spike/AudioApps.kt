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
        found += RouteStore.all(context).keys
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
 * Saved routes: app package to output, by the output's type and address,
 * which stay the same when a Bluetooth device reconnects. Sent to the
 * helper whenever they change and whenever it starts.
 */
object RouteStore {
    data class Output(val type: Int, val address: String) {
        fun matches(d: AudioDeviceInfo) = d.type == type && d.address == address
    }

    fun all(context: Context): Map<String, Output> {
        val json = JSONObject(prefs(context).getString("routes", "{}")!!)
        return json.keys().asSequence().associateWith {
            val o = json.getJSONObject(it)
            Output(o.getInt("type"), o.getString("address"))
        }
    }

    /**
     * Saves pkg's route to device, or removes it when device is null, and
     * sends the routes to the helper. Blocks: call off the main thread.
     */
    fun choose(context: Context, pkg: String, device: AudioDeviceInfo?) {
        val json = JSONObject(prefs(context).getString("routes", "{}")!!)
        if (device == null) {
            json.remove(pkg)
        } else {
            json.put(pkg, JSONObject().put("type", device.type).put("address", device.address))
        }
        prefs(context).edit().putString("routes", json.toString()).apply()
        push(context)
    }

    /** Sends the saved routes to the helper, by UID. */
    fun push(context: Context) {
        val routes = JSONArray()
        for ((pkg, out) in all(context)) {
            val uid = try {
                context.packageManager.getApplicationInfo(pkg, 0).uid
            } catch (_: Exception) {
                continue // uninstalled
            }
            routes.put(JSONObject().put("uid", uid).put("type", out.type).put("address", out.address))
        }
        HelperClient.call(context, JSONObject().put("cmd", "set-routes").put("routes", routes))
        Log.i("SonaSpike", "sent ${routes.length()} saved routes to the helper")
    }

    private fun prefs(context: Context) = context.getSharedPreferences("routes", Context.MODE_PRIVATE)
}
