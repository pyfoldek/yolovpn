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

    @Test
    fun russianAppsAreOutsideUnlessTheyWereMoved() {
        val installed = listOf("ru.rostel", "com.vkontakte.android", "org.example")
        assertEquals(setOf("ru.rostel", "com.vkontakte.android"), Settings().let { it.copy(apps = it.placed(installed)).outside() })
        assertEquals(setOf("ru.rostel"), Settings(apps = mapOf("com.vkontakte.android" to Room.FAST)).let { it.copy(apps = it.placed(installed)).outside() })
        assertTrue(Settings(russian = false).placed(installed).isEmpty())
    }

    @Test
    fun everybodyStartsWithTheSmartChoice() {
        val s = json.decodeFromString<Settings>("""{"way":"bridge","bypass":"sni"}""")
        assertEquals("smart", s.prefer)
        assertEquals("smart", json.parseToJsonElement(s.toCore { null }).jsonObject["prefer"]!!.jsonPrimitive.content)
    }

    @Test
    fun waysOfAServer() {
        val s = json.decodeFromString<Server>(
            """{"id":"a","name":"A","links":[{"kind":"awg","awg":{"addresses":["10.77.0.2/32"],"params":{"jc":"4"}}},{"kind":"xray","xray":{}},{"kind":"wg","awg":{}},
            {"kind":"bridge","xray":{"streamSettings":{"xhttpSettings":{}}}},{"kind":"bridge","xray":{"streamSettings":{"realitySettings":{}}}}]}""",
        )
        assertEquals(setOf("awg", "xray", "wg", "cdn", "sni", "call"), s.ways())
        val file = json.decodeFromString<Server>("""{"id":"b","name":"B","links":[{"kind":"awg","awg":{"addresses":["10.8.0.2/32"]}}]}""")
        assertEquals(setOf("wg"), file.ways())
    }
}
