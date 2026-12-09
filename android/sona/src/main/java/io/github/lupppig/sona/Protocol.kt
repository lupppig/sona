package io.github.lupppig.sona

import org.json.JSONArray
import org.json.JSONObject

/**
 * The messages between an app and its helper, and how settings are saved.
 * Each connection carries the helper's token, one JSON request and one
 * JSON reply, a line each. Every request names the protocol version, so a
 * helper left running from an older version of the app refuses requests
 * it may not understand.
 *
 * The helper keeps nothing: the app sends the whole state (`apply`)
 * whenever it changes and whenever the helper starts.
 */
internal object Protocol {
    const val VERSION = 1

    /** A player's state when it is playing (AudioPlaybackConfiguration.PLAYER_STATE_STARTED). */
    const val PLAYER_STARTED = 2

    /** The gain for a volume slider's position: a square law. */
    fun gain(volume: Float) = volume * volume

    fun request(cmd: String): JSONObject = JSONObject().put("cmd", cmd).put("protocol", VERSION)

    /** The state to apply, for apps by UID. */
    fun applyRequest(apps: Map<Int, AppSettings>, playTogether: Boolean): JSONObject {
        val list = JSONArray()
        for ((uid, s) in apps) {
            if (s.isDefault) continue
            list.put(JSONObject().apply {
                put("uid", uid)
                s.output?.let { put("output", encode(it)) }
                put("gain", if (s.muted) 0.0 else gain(s.volume).toDouble())
            })
        }
        return request("apply").put("apps", list).put("playTogether", playTogether)
    }

    data class Route(val uid: Int, val output: Output)

    /** An apply request, as the helper uses it. */
    data class State(val routes: List<Route>, val gains: Map<Int, Float>, val playTogether: Boolean)

    fun parseApply(req: JSONObject): State {
        val apps = req.getJSONArray("apps")
        val routes = mutableListOf<Route>()
        val gains = mutableMapOf<Int, Float>()
        for (i in 0 until apps.length()) {
            val a = apps.getJSONObject(i)
            val uid = a.getInt("uid")
            a.optJSONObject("output")?.let { routes += Route(uid, decodeOutput(it)) }
            val g = a.optDouble("gain", 1.0).toFloat()
            if (g != 1f) gains[uid] = g
        }
        return State(routes, gains, req.optBoolean("playTogether"))
    }

    // Saved settings, by package.

    fun encode(settings: Map<String, AppSettings>): String {
        val json = JSONObject()
        for ((pkg, s) in settings) {
            if (s.isDefault) continue
            json.put(pkg, JSONObject().apply {
                s.output?.let { put("output", encode(it)) }
                put("volume", s.volume.toDouble())
                put("muted", s.muted)
            })
        }
        return json.toString()
    }

    fun decode(saved: String): Map<String, AppSettings> {
        val json = JSONObject(saved)
        return json.keys().asSequence().associateWith {
            val o = json.getJSONObject(it)
            AppSettings(
                output = o.optJSONObject("output")?.let(::decodeOutput),
                volume = o.optDouble("volume", 1.0).toFloat().coerceIn(0f, 1f),
                muted = o.optBoolean("muted"),
            )
        }
    }

    private fun encode(o: Output) = JSONObject().put("type", o.type).put("address", o.address)

    private fun decodeOutput(o: JSONObject) = Output(o.getInt("type"), o.getString("address"))
}
