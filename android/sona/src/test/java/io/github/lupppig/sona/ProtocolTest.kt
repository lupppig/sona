package io.github.lupppig.sona

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test

class ProtocolTest {
    private val headset = Output(type = 3, address = "")
    private val speaker = Output(type = 8, address = "92:76:4E:52:FF:C7")

    @Test
    fun settingsSurviveSaving() {
        val saved = mapOf(
            "com.spotify.music" to AppSettings(output = speaker, volume = 0.5f),
            "com.google.android.youtube" to AppSettings(output = headset, muted = true),
            "com.example.quiet" to AppSettings(volume = 0.25f),
        )
        assertEquals(saved, Protocol.decode(Protocol.encode(saved)))
    }

    @Test
    fun defaultSettingsAreNotSaved() {
        val saved = Protocol.decode(Protocol.encode(mapOf("com.example.app" to AppSettings())))
        assertTrue(saved.isEmpty())
    }

    @Test
    fun savedVolumeOutOfRangeIsClamped() {
        val saved = Protocol.decode("""{"a":{"volume":1.7},"b":{"volume":-1}}""")
        assertEquals(1f, saved["a"]!!.volume)
        assertEquals(0f, saved["b"]!!.volume)
    }

    @Test
    fun volumeOutOfRangeIsRefused() {
        assertThrows(IllegalArgumentException::class.java) { AppSettings(volume = 1.5f) }
    }

    @Test
    fun theHelperGetsRoutesAndGains() {
        val req = Protocol.applyRequest(
            mapOf(
                10220 to AppSettings(output = speaker, volume = 0.5f),
                10180 to AppSettings(output = headset, volume = 0.8f, muted = true),
                10300 to AppSettings(volume = 0.1f),
                10400 to AppSettings(),
            ),
            playTogether = true,
        )
        // It crosses the socket as a line of text.
        val state = Protocol.parseApply(JSONObject(req.toString()))

        assertEquals(Protocol.VERSION, req.getInt("protocol"))
        assertEquals(
            listOf(Protocol.Route(10220, speaker), Protocol.Route(10180, headset)),
            state.routes,
        )
        // A square law; muted is silent whatever the volume.
        assertEquals(mapOf(10220 to 0.25f, 10180 to 0f, 10300 to 0.01f), state.gains.mapValues { round(it.value) })
        assertTrue(state.playTogether)
    }

    @Test
    fun noAppsClearsTheHelper() {
        val state = Protocol.parseApply(JSONObject(Protocol.applyRequest(emptyMap(), playTogether = false).toString()))
        assertTrue(state.routes.isEmpty())
        assertTrue(state.gains.isEmpty())
        assertFalse(state.playTogether)
    }

    @Test
    fun halfwayIsAboutTwelveDecibelsDown() {
        val db = 20 * kotlin.math.log10(Protocol.gain(0.5f))
        assertEquals(-12.04f, db, 0.01f)
        assertEquals(1f, Protocol.gain(1f))
        assertEquals(0f, Protocol.gain(0f))
    }

    private fun round(f: Float) = Math.round(f * 1e4f) / 1e4f
}
