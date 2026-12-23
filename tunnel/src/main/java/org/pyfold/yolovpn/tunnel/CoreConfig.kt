package org.pyfold.yolovpn.tunnel

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.add
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put

val json = Json {
    ignoreUnknownKeys = true
    encodeDefaults = true
    coerceInputValues = true
}

/** The settings as the core wants them. [uid] finds the app of a package, null if it is not installed. */
fun Settings.toCore(uid: (String) -> Int?): String = buildJsonObject {
    put("servers", buildJsonArray { servers.forEach { add(json.encodeToJsonElement(Server.serializer(), it)) } })
    put("rooms", buildJsonArray {
        rooms.forEach { r ->
            add(buildJsonObject {
                put("id", r.id)
                put("kind", r.kind)
                // a server that was deleted must not leave the room with a list that nothing matches
                val known = r.servers.filter { id -> servers.any { it.id == id } }
                put("servers", buildJsonArray { known.forEach { add(it) } })
                put("entry", r.entry)
                put("exit", r.exit)
            })
        }
    })
    put("apps", JsonObject(apps.entries.mapNotNull { (p, room) -> uid(p)?.let { it.toString() to JsonPrimitive(room) } }.toMap()))
    put("default", home)
    put("dns", buildJsonObject {
        put("address", dns.address)
        put("name", dns.name)
    })
    put("block", buildJsonArray { block.forEach { add(it) } })
    put("allow", buildJsonArray { allow.forEach { add(it) } })
    put("trackers", trackers)
    put("prefer", prefer)
}.toString()

/** Apps that go past the tunnel altogether, at the full speed of the network. */
fun Settings.outside(): Set<String> {
    val direct = rooms.filter { it.kind == Room.DIRECT }.map { it.id }.toSet()
    return apps.filterValues { it in direct }.keys
}
