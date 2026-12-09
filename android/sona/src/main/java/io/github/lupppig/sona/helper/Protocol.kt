package io.github.lupppig.sona.helper

import android.media.AudioDeviceInfo
import org.json.JSONObject

/** An output device, by type and address, which stay the same when it reconnects. */
internal data class Output(val type: Int, val address: String) {
    fun matches(d: AudioDeviceInfo) = d.type == type && d.address == address
}

/**
 * The helper's side of the protocol, described in Go in platform/android.
 * The app sends the whole state with apply, which is parsed here.
 */
internal object Protocol {
    /** An apply request: each app's output and gain, by UID. */
    data class State(val routes: Map<Int, Output>, val gains: Map<Int, Float>, val playTogether: Boolean)

    fun parseApply(req: JSONObject): State {
        val apps = req.getJSONArray("apps")
        val routes = mutableMapOf<Int, Output>()
        val gains = mutableMapOf<Int, Float>()
        for (i in 0 until apps.length()) {
            val a = apps.getJSONObject(i)
            val uid = a.getInt("uid")
            a.optJSONObject("output")?.let { routes[uid] = Output(it.getInt("type"), it.getString("address")) }
            val g = a.optDouble("gain", 1.0).toFloat().coerceIn(0f, 1f)
            if (g != 1f) gains[uid] = g
        }
        return State(routes, gains, req.optBoolean("playTogether"))
    }
}
