package org.pyfold.yolovpn.tunnel

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonPrimitive

/** All that the user has set. Kept encrypted, see [Store]. */
@Serializable
data class Settings(
    val servers: List<Server> = emptyList(),
    val rooms: List<Room> = Room.standard,
    /** package -> room id */
    val apps: Map<String, String> = emptyMap(),
    val home: String = Room.FAST,
    // was "dns" in 0.1.0, where Quad9 was the first choice
    @SerialName("resolver") val dns: Dns = Dns.all.first(),
    val block: List<String> = emptyList(),
    val allow: List<String> = emptyList(),
    val trackers: Boolean = true,
    // was "way" up to 0.4.1, where the bypass was the first choice: now everybody starts with the smart one
    /** "smart", "fast" for never a bypass, or the only way to use, see [Way] */
    @SerialName("mode") val prefer: String = "smart",
    /** Russian apps and sites go past the VPN */
    val russian: Boolean = true,
    val wall: Wall = Wall(),
    /** the server that comes with the app has been offered once */
    val met: Boolean = false,
    /** the devices of the access point go through the VPN too, needs root */
    val share: Boolean = false,
    /** the second network next to Wi-Fi: off, guard, sum */
    val twin: String = "off",
    val spareDns: Boolean = true,
    /** trackers get an empty answer instead of "no such name" */
    val traps: Boolean = false,
    /** packages that keep the network in a panic */
    val panicAllow: List<String> = emptyList(),
    val shake: Boolean = false,
    val pauseOnMobile: Boolean = false,
    val trusted: List<Trusted> = emptyList(),
    val subscriptions: List<String> = emptyList(),
    val hideNotification: Boolean = false,
    val secureScreen: Boolean = false,
    val look: Look = Look(),
)

@Serializable
data class Server(val id: String, val name: String, val links: List<JsonObject> = emptyList(), val source: String = "", val token: String = "") {
    fun kinds() = links.mapNotNull { it["kind"]?.jsonPrimitive?.content }
    fun has(kind: String) = kind in kinds()

    /** What can be picked by hand. A server of one's own answers calls too, though no link says so. */
    fun ways(): Set<String> = links.mapTo(HashSet()) { Way.of(it) }.apply { if (links.any(Way::own)) add("call") }
}

/** The ways to a server by the names that the core has for them. */
object Way {
    val all = listOf("awg", "wg", "hy2", "xray", "ss", "call", "cdn", "sni")

    fun name(way: String) = when (way) {
        "awg" -> "AmneziaWG"
        "wg" -> "WireGuard"
        "hy2" -> "Hysteria 2"
        "xray" -> "Reality"
        "ss" -> "Shadowsocks"
        "call" -> "Под звонок"
        "cdn" -> "Обход через Gcore"
        "sni" -> "Обход SNI"
        "s3" -> "Обход через хранилище"
        else -> ""
    }

    fun of(link: JsonObject): String {
        val kind = link["kind"]?.jsonPrimitive?.content.orEmpty()
        val stream = (link["xray"] as? JsonObject)?.get("streamSettings") as? JsonObject
        return when {
            kind == "awg" && ((link["awg"] as? JsonObject)?.get("params") as? JsonObject).isNullOrEmpty() -> "wg"
            kind != "bridge" -> kind
            stream?.containsKey("xdriveSettings") == true -> "s3"
            stream?.containsKey("realitySettings") == true -> "sni"
            else -> "cdn"
        }
    }

    fun bypass(way: String) = way == "cdn" || way == "sni" || way == "s3"

    internal fun own(link: JsonObject): Boolean {
        if (link["kind"]?.jsonPrimitive?.content != "awg") return false
        val a = (link["awg"] as? JsonObject)?.get("addresses") as? JsonArray ?: return false
        return a.any { it.jsonPrimitive.content.startsWith("10.77.0.") }
    }
}

@Serializable
data class Room(
    val id: String,
    val kind: String,
    val name: String,
    val icon: String,
    val servers: List<String> = emptyList(),
    val entry: String = "",
    val exit: String = "",
    val noise: Boolean = false,
) {
    companion object {
        const val DIRECT = "direct"
        const val VPN = "vpn"
        const val CHAIN = "chain"
        const val BLOCK = "block"
        const val FAST = "fast"
        val standard = listOf(
            Room(FAST, VPN, "Быстрая", "bolt"),
            Room("quiet", CHAIN, "Тихая", "shield"),
            Room("direct", DIRECT, "Прямая", "public"),
            Room("deaf", BLOCK, "Глухая", "block"),
        )
    }
}

@Serializable
data class Dns(val title: String, val address: String, val name: String) {
    companion object {
        val all = listOf(
            Dns("Мой DNS", "193.33.167.81", "dns.pyfold.org"),
            Dns("Quad9", "9.9.9.9", "dns.quad9.net"),
            Dns("Cloudflare", "1.1.1.1", "one.one.one.one"),
            Dns("AdGuard", "94.140.14.14", "dns.adguard-dns.com"),
            Dns("Mullvad", "194.242.2.2", "dns.mullvad.net"),
        )

        /** Asked when the chosen one is silent. */
        fun spare(chosen: Dns) = all.drop(1).first { it.address != chosen.address }
    }
}

/** A Wi-Fi known by its router, so that the app needs no access to the location. */
@Serializable
data class Trusted(val name: String, val print: String)

@Serializable
data class Look(
    val seed: Int = 0xFF6750A4.toInt(),
    val wallpaper: Boolean = false,
    /** system, dark, light */
    val theme: String = "system",
    val amoled: Boolean = false,
    val corners: Float = 1f,
    val density: Float = 1f,
    /** the figure of the button on the main screen */
    val figure: String = "flower",
    val tiles: List<String> = listOf("speed", "rooms", "check"),
)

/** What the service tells the screens. */
@Serializable
data class TunnelState(
    val phase: Phase = Phase.OFF,
    val error: String = "",
    val since: Long = 0,
    val network: String = "",
    val networkPrint: String = "",
    val lockdown: Boolean = false,
    val alwaysOn: Boolean = false,
    val panic: Boolean = false,
    /** what has become of sharing the VPN, empty if it is not shared */
    val shared: String = "",
    val core: CoreState = CoreState(),
)

@Serializable
enum class Phase { OFF, SEARCH, ON, PAUSED, FAIL }

@Serializable
data class CoreState(val rooms: Map<String, LinkState> = emptyMap(), val up: Long = 0, val down: Long = 0, val open: Long = 0, val spare: Boolean = false, val whitelist: Boolean = false)

@Serializable
data class LinkState(
    val server: String = "",
    val kind: String = "",
    val ping: Int = 0,
    val state: String = "",
    val error: String = "",
    val pings: Map<String, Int> = emptyMap(),
    val session: Boolean = false,
    val owner: Boolean = false,
    val second: Boolean = false,
)

@Serializable
data class Flow(
    val uid: Int,
    val host: String,
    val room: String,
    val up: Long,
    val down: Long,
    val count: Int,
    val blocked: Boolean,
    val last: Long,
)

@Serializable
data class Trace(val ip: String = "", val country: String = "", val error: String = "")

@Serializable
data class Checkup(val inside: Trace = Trace(), val outside: Trace = Trace(), val dns: Boolean = false, val encrypted: Boolean = false)
