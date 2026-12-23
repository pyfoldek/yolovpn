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
fun Settings.toCore(network: String = "", lessons: JsonObject? = null, panic: Boolean = false, uid: (String) -> Int?): String = buildJsonObject {
    put("servers", buildJsonArray { servers.forEach { add(json.encodeToJsonElement(Server.serializer(), it)) } })
    put("rooms", buildJsonArray {
        if (panic) add(buildJsonObject {
            put("id", "panic")
            put("kind", Room.BLOCK)
        })
        rooms.forEach { r ->
            add(buildJsonObject {
                put("id", r.id)
                put("kind", r.kind)
                // a server that was deleted must not leave the room with a list that nothing matches
                val known = r.servers.filter { id -> servers.any { it.id == id } }
                put("servers", buildJsonArray { known.forEach { add(it) } })
                put("entry", r.entry)
                put("exit", r.exit)
                put("noise", r.noise)
            })
        }
    })
    // in a panic everything is cut off but the chosen apps, which stay where they are
    val placed = if (panic) panicAllow.associateWith { apps[it] ?: home } else apps
    put("apps", JsonObject(placed.entries.mapNotNull { (p, room) -> uid(p)?.let { it.toString() to JsonPrimitive(room) } }.toMap()))
    put("default", if (panic) "panic" else home)
    put("traps", traps)
    put("dns", buildJsonObject {
        put("address", dns.address)
        put("name", dns.name)
    })
    put("block", buildJsonArray { block.forEach { add(it) } })
    put("allow", buildJsonArray { allow.forEach { add(it) } })
    put("trackers", trackers)
    put("prefer", prefer)
    put("bypass", bypass)
    put("local", russian)
    put("twin", twin)
    if (spareDns) {
        val d = Dns.spare(dns)
        put("backup", buildJsonObject {
            put("address", d.address)
            put("name", d.name)
        })
    }
    if (network.isNotEmpty()) put("network", network)
    if (lessons != null) put("lessons", lessons)
}.toString()

/** Apps that go past the tunnel altogether, at the full speed of the network. */
fun Settings.outside(panic: Boolean = false): Set<String> {
    val direct = rooms.filter { it.kind == Room.DIRECT }.map { it.id }.toSet()
    return apps.filter { (p, room) -> room in direct && (!panic || p in panicAllow) }.keys
}
