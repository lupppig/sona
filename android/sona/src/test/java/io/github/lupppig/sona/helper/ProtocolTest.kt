package io.github.lupppig.sona.helper

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

class ProtocolTest {
    /**
     * The request platform/android's TestSettingsReachTheHelper checks Go
     * sends, so the two sides can't drift apart.
     */
    @Test
    fun parsesWhatGoSends() {
        val golden = File("../../platform/android/testdata/apply.json").readText()
        val state = Protocol.parseApply(JSONObject(golden))
        assertEquals(JSONObject(golden).getInt("protocol"), HelperMain.PROTOCOL)
        assertEquals(mapOf(10220 to Output(8, "92:76:4E:52:FF:C7")), state.routes)
        // Full volume needs no setting; YouTube is muted.
        assertEquals(mapOf(10180 to 0f, 10220 to 0.25f), state.gains)
        assertTrue(state.playTogether)
    }

    @Test
    fun noAppsClearsEverything() {
        val state = Protocol.parseApply(JSONObject("""{"cmd":"apply","protocol":2,"apps":[]}"""))
        assertTrue(state.routes.isEmpty())
        assertTrue(state.gains.isEmpty())
        assertFalse(state.playTogether)
    }

    @Test
    fun gainsAreKeptInRange() {
        val state = Protocol.parseApply(JSONObject("""{"apps":[{"uid":1,"gain":4},{"uid":2,"gain":-1}]}"""))
        assertEquals(mapOf(2 to 0f), state.gains)
    }
}
