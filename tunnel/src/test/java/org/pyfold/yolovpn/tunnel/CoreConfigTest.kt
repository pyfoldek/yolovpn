package org.pyfold.yolovpn.tunnel

import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class CoreConfigTest {
    @Test
    fun appsBecomeUidsAndDeletedServersLeave() {
        val s = Settings(
            servers = listOf(Server("a", "A")),
            rooms = Room.standard.map { if (it.id == "fast") it.copy(servers = listOf("a", "gone")) else it },
            apps = mapOf("bank" to "direct", "missing" to "deaf", "calc" to "deaf"),
        )
        val c = json.parseToJsonElement(s.toCore { mapOf("bank" to 10001, "calc" to 10002)[it] }).jsonObject
        assertEquals(setOf("10001", "10002"), c["apps"]!!.jsonObject.keys)
        assertEquals(listOf("a"), c["rooms"]!!.jsonArray[0].jsonObject["servers"]!!.jsonArray.map { it.jsonPrimitive.content })
        assertEquals(setOf("bank"), s.outside())
    }

    @Test
    fun settingsOfAnOlderVersionAreRead() {
        val s = json.decodeFromString<Settings>("""{"servers":[],"unknown":1}""")
        assertTrue(s.trackers)
        assertEquals(4, s.rooms.size)
    }
}
