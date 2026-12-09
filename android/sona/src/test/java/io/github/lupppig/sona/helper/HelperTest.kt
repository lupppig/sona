package io.github.lupppig.sona.helper

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.BufferedReader
import java.io.File
import java.io.StringReader

class HelperTest {
    /**
     * The request platform/android's TestSettingsReachTheHelper checks Go
     * sends, so the two sides can't drift apart.
     */
    @Test
    fun parsesWhatGoSends() {
        val golden = File("../../platform/android/testdata/apply.json").readText()
        val state = Protocol.parseApply(JSONObject(golden))
        assertEquals(JSONObject(golden).getInt("protocol"), Protocol.VERSION)
        assertEquals(mapOf(10220 to Protocol.Output(8, "92:76:4E:52:FF:C7")), state.routes)
        // Full volume needs no setting; YouTube is muted.
        assertEquals(mapOf(10180 to 0f, 10220 to 0.25f), state.gains)
        assertTrue(state.playTogether)
    }

    @Test
    fun noAppsClearsEverything() {
        val state = Protocol.parseApply(JSONObject("""{"cmd":"apply","protocol":3,"apps":[]}"""))
        assertTrue(state.routes.isEmpty())
        assertTrue(state.gains.isEmpty())
        assertFalse(state.playTogether)
    }

    @Test
    fun gainsAreKeptInRange() {
        val state = Protocol.parseApply(JSONObject("""{"apps":[{"uid":1,"gain":4},{"uid":2,"gain":-1}]}"""))
        assertEquals(mapOf(2 to 0f), state.gains)
    }

    /** From a phone: the app on port 0x9A3C talks to the helper on 0x8283. */
    private val table = """
          sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
           0: 0100007F:8283 00000000:0000 0A 00000000:00000000 00:00000000 00000000  2000        0 876854 1 0000000000000000 100 0 0 10 0
           1: 0100007F:8283 0100007F:9A3C 01 00000000:00000000 00:00000000 00000000  2000        0 876900 1 0000000000000000 20 4 30 10 -1
           2: 0100007F:9A3C 0100007F:8283 01 00000000:00000000 00:00000000 00000000 10159        0 876899 1 0000000000000000 20 4 30 10 -1
    """.trimIndent()

    @Test
    fun findsTheClientsUid() {
        assertEquals(10159, Peers.find(BufferedReader(StringReader(table)), 0x9A3C, 0x8283))
    }

    @Test
    fun anUnknownClientHasNoUid() {
        assertEquals(-1, Peers.find(BufferedReader(StringReader(table)), 0x1234, 0x8283))
    }
}
