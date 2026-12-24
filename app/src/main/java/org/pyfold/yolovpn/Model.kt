package org.pyfold.yolovpn

import android.app.Application
import android.content.Intent
import android.content.pm.ApplicationInfo
import android.graphics.Bitmap
import android.net.Uri
import androidx.compose.runtime.Immutable
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.core.graphics.drawable.toBitmap
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import com.google.zxing.BarcodeFormat
import com.google.zxing.EncodeHintType
import com.google.zxing.qrcode.QRCodeWriter
import com.google.zxing.qrcode.decoder.ErrorCorrectionLevel
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable
import org.pyfold.yolo.core.mobile.Installer
import org.pyfold.yolo.core.mobile.Mobile
import kotlinx.serialization.json.jsonPrimitive
import org.pyfold.yolovpn.tunnel.Checkup
import org.pyfold.yolovpn.tunnel.CoreState
import org.pyfold.yolovpn.tunnel.Firewall
import org.pyfold.yolovpn.tunnel.Flow
import org.pyfold.yolovpn.tunnel.Russian
import org.pyfold.yolovpn.tunnel.placed
import org.pyfold.yolovpn.tunnel.Room
import org.pyfold.yolovpn.tunnel.Server
import org.pyfold.yolovpn.tunnel.Settings
import org.pyfold.yolovpn.tunnel.TunnelState
import org.pyfold.yolovpn.tunnel.json
import java.util.concurrent.ConcurrentHashMap

@Immutable
data class AppInfo(val name: String, val title: String, val uid: Int, val system: Boolean)

@Immutable
data class Speed(val up: Long = 0, val down: Long = 0, val past: List<Long> = emptyList(), val core: CoreState = CoreState())

@Immutable
data class SshForm(
    val address: String = "",
    val user: String = "root",
    val password: String = "",
    val key: String = "",
    val fingerprint: String = "",
    val step: String = "",
    val busy: Boolean = false,
    val error: String = "",
)

@Serializable
@Immutable
data class Guest(val id: String, val name: String, val until: Long = 0, val limit: Long = 0, val used: Long = 0, val open: Boolean = true)

/** The guests of one server, as it has told them. */
@Serializable
@Immutable
data class Guests(val server: String = "", val guests: List<Guest> = emptyList(), val link: String = "", val error: String = "", val busy: Boolean = false)

@Serializable
private data class GuestRequest(val op: String, val name: String = "", val days: Int = 0, val gb: Double = 0.0, val id: String = "")

/** Everything that the screens show, in one piece, so that they can be drawn without a phone. */
@Immutable
data class Ui(
    val settings: Settings = Settings(),
    val tunnel: TunnelState = TunnelState(),
    val speed: Speed = Speed(),
    val apps: List<AppInfo> = emptyList(),
    val flows: List<Flow> = emptyList(),
    val checkup: Checkup? = null,
    val checking: Boolean = false,
    val message: String = "",
    val busy: Boolean = false,
    val ssh: SshForm? = null,
    val guests: Guests? = null,
    /** packets that the firewall has stopped, by uid */
    val stopped: Map<String, Long> = emptyMap(),
)

@Serializable
private data class SshRequest(val address: String, val user: String, val password: String, val key: String, val fingerprint: String)

class Model(app: Application) : AndroidViewModel(app) {
    private val hub = app.hub

    private data class Own(
        val speed: Speed = Speed(), val apps: List<AppInfo> = emptyList(), val flows: List<Flow> = emptyList(), val checkup: Checkup? = null,
        val checking: Boolean = false, val message: String = "", val busy: Boolean = false, val ssh: SshForm? = null,
        val guests: Guests? = null, val stopped: Map<String, Long> = emptyMap(),
    )

    private val own = MutableStateFlow(Own())

    private var placedFor: Pair<Settings, List<AppInfo>>? = null
    private var placed = Settings()

    /** The screens see every app where it really is, also those that are outside of the VPN by themselves. */
    @Synchronized
    private fun seen(s: Settings, apps: List<AppInfo>): Settings {
        if (placedFor?.first !== s || placedFor?.second !== apps) {
            placedFor = s to apps
            placed = s.copy(apps = s.placed(apps.map { it.name }))
        }
        return placed
    }

    private fun join(s: Settings, t: TunnelState, o: Own) = Ui(seen(s, o.apps), t, o.speed, o.apps, o.flows, o.checkup, o.checking, o.message, o.busy, o.ssh, o.guests, o.stopped)
    val ui: StateFlow<Ui> = combine(hub.settings, hub.state, own, ::join)
        .stateIn(viewModelScope, SharingStarted.Eagerly, join(hub.settings.value, hub.state.value, own.value))

    init {
        viewModelScope.launch(Dispatchers.IO) {
            val apps = loadApps()
            own.update { it.copy(apps = apps) }
        }
        viewModelScope.launch { hub.said.collect { if (it.isNotEmpty()) { say(it); hub.said.value = "" } } }
    }

    private fun loadApps(): List<AppInfo> {
        val pm = getApplication<Application>().packageManager
        val open = pm.queryIntentActivities(Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER), 0).map { it.activityInfo.packageName }.toSet()
        return pm.getInstalledApplications(0)
            .filter { it.packageName != getApplication<Application>().packageName }
            .map { AppInfo(it.packageName, it.loadLabel(pm).toString(), it.uid, it.flags and ApplicationInfo.FLAG_SYSTEM != 0 && it.packageName !in open) }
            .sortedWith(compareBy({ it.system }, { it.title.lowercase() }))
    }

    /** Runs while the main screen can be seen. */
    suspend fun watchSpeed() {
        var last: CoreState? = null
        var time = 0L
        while (viewModelScope.isActive) {
            val t = hub.tunnel
            val s = withContext(Dispatchers.IO) { runCatching { json.decodeFromString(TunnelState.serializer(), t!!.state()).core }.getOrNull() }
            val now = System.nanoTime()
            val before = last
            if (s != null && before != null && s.down >= before.down && s.up >= before.up) {
                val sec = (now - time) / 1e9
                val down = ((s.down - before.down) / sec).toLong()
                val up = ((s.up - before.up) / sec).toLong()
                own.update { it.copy(speed = Speed(up, down, (it.speed.past + down).takeLast(48), s)) }
            } else if (s != null) {
                own.update { it.copy(speed = Speed(core = s)) }
            }
            last = s
            time = now
            delay(1000)
        }
    }

    suspend fun watchFlows() {
        while (true) {
            val l = withContext(Dispatchers.IO) { runCatching { json.decodeFromString<List<Flow>>(hub.tunnel!!.flows()) }.getOrDefault(emptyList()) }
            own.update { it.copy(flows = l) }
            delay(1500)
        }
    }

    suspend fun watchStopped() {
        while (true) {
            val m = withContext(Dispatchers.IO) { Firewall.stopped() }
            own.update { it.copy(stopped = m) }
            delay(4000)
        }
    }

    fun clearFlows() {
        viewModelScope.launch(Dispatchers.IO) {
            runCatching { hub.tunnel?.clearFlows() }
            own.update { it.copy(flows = emptyList()) }
        }
    }

    fun start() = hub.start()
    fun stop() = hub.stop()
    fun panic() = hub.panic()
    fun change(f: (Settings) -> Settings) = hub.change(f)
    fun say(text: String) = own.update { it.copy(message = text) }

    fun move(app: String, room: String?) = change { s ->
        // a Russian app is outside by itself, so that it stays in the VPN has to be written down
        s.copy(apps = if (room == null || room == s.home) (if (s.russian && Russian.app(app)) s.apps + (app to s.home) else s.apps - app) else s.apps + (app to room))
    }

    fun check() {
        if (own.value.checking) return
        own.update { it.copy(checking = true) }
        viewModelScope.launch(Dispatchers.IO) {
            val c = runCatching { json.decodeFromString(Checkup.serializer(), hub.tunnel!!.check()) }.getOrNull()
            own.update { it.copy(checking = false, checkup = c) }
        }
    }

    // --- guests

    fun guests(server: String?) {
        own.update { it.copy(guests = server?.let { id -> Guests(id) }) }
        if (server != null) askGuests(GuestRequest("list"))
    }

    fun invite(name: String, days: Int, gb: Int) = askGuests(GuestRequest("add", name, days, gb.toDouble()))
    fun dismiss(id: String) = askGuests(GuestRequest("remove", id = id))
    fun closeInvitation() = own.update { it.copy(guests = it.guests?.copy(link = "")) }

    private fun askGuests(r: GuestRequest) {
        val before = own.value.guests ?: return
        if (before.busy) return
        own.update { it.copy(guests = before.copy(busy = true, error = "")) }
        viewModelScope.launch(Dispatchers.IO) {
            val got = runCatching { json.decodeFromString(Guests.serializer(), hub.tunnel!!.guests(before.server, json.encodeToString(r))) }.getOrElse { Guests(error = "Сервер не ответил") }
            own.update { o ->
                if (o.guests?.server != before.server) return@update o
                val list = if (got.error.isEmpty() || got.guests.isNotEmpty()) got.guests else before.guests
                o.copy(guests = Guests(before.server, list, got.link, got.error))
            }
        }
    }

    private fun reason(e: Throwable) = e.message?.takeIf { it.isNotBlank() } ?: "Не получилось"

    private fun accept(list: List<Server>) {
        change { s ->
            // what comes again takes the place of what was there, its name stays
            val fresh = list.map { n -> s.servers.firstOrNull { it.id == n.id }?.let { o -> n.copy(name = o.name, links = n.links + o.links.filter { l -> l.isTold() && !n.has(l["kind"]!!.jsonPrimitive.content) }) } ?: n }.distinctBy { it.id }
            // the server that came with the app makes way for one's own
            val all = s.servers.filter { o -> fresh.none { it.id == o.id } && o.id != hub.door?.id } + fresh
            s.copy(servers = all, rooms = s.rooms.map { r -> chain(r, all) })
        }
        say(if (list.size == 1) "Добавлен: ${list[0].name}" else "Добавлено серверов: ${list.size}")
    }

    /** As soon as there are two servers the quiet room gets its chain by itself. */
    private fun chain(r: Room, all: List<Server>): Room {
        if (r.kind != Room.CHAIN || r.entry.isNotEmpty() && r.exit.isNotEmpty()) return r
        val exit = all.lastOrNull { it.has("awg") } ?: return r
        val entry = all.firstOrNull { it.id != exit.id } ?: return r
        return r.copy(entry = entry.id, exit = exit.id)
    }

    /** The server that comes with the app, if it is not in the list. */
    fun door() = hub.door?.takeIf { d -> hub.settings.value.servers.none { it.id == d.id } }
    fun addDoor() = door()?.let { d -> change { it.copy(servers = it.servers + d) } }

    fun import(text: String) = load { Mobile.importServers(text) }

    fun importFile(uri: Uri) = load {
        val b = getApplication<Application>().contentResolver.openInputStream(uri)!!.use { s ->
            val b = ByteArray(1 shl 20)
            var n = 0
            while (n < b.size) {
                val k = s.read(b, n, b.size - n)
                if (k < 0) break
                n += k
            }
            b.copyOf(n)
        }
        Mobile.importServers(String(b))
    }

    fun subscribe(url: String) {
        load {
            val s = Mobile.subscribe(url)
            change { it.copy(subscriptions = (it.subscriptions + url.trim()).distinct()) }
            s
        }
    }

    fun refreshSubscriptions() {
        val urls = hub.settings.value.subscriptions
        own.update { it.copy(busy = true) }
        viewModelScope.launch(Dispatchers.IO) {
            var failed = 0
            for (u in urls) {
                runCatching { json.decodeFromString<List<Server>>(Mobile.subscribe(u)) }
                    .onSuccess { fresh -> change { s -> s.copy(servers = s.servers.filter { it.source != u } + fresh) } }
                    .onFailure { failed++ }
            }
            own.update { it.copy(busy = false, message = if (failed == 0) "Подписки обновлены" else "Не обновилось подписок: $failed") }
        }
    }

    private fun load(f: () -> String) {
        own.update { it.copy(busy = true) }
        viewModelScope.launch(Dispatchers.IO) {
            runCatching { json.decodeFromString<List<Server>>(f()) }.onSuccess(::accept).onFailure { say(reason(it)) }
            own.update { it.copy(busy = false) }
        }
    }

    /** Another phone gets keys of its own from the server that comes with the app. */
    fun link(s: Server): String = runCatching { Mobile.bundle(json.encodeToString(listOf(if (s.token.isEmpty()) s else s.copy(links = s.links.filter { it.isShared() })))) }.getOrDefault("")

    // --- a server of one's own

    fun ssh(f: SshForm?) = own.update { it.copy(ssh = f) }

    private fun request(f: SshForm) = json.encodeToString(SshRequest(f.address.trim(), f.user.trim(), f.password, f.key.trim(), f.fingerprint))

    fun askFingerprint() = step { f ->
        val p = Mobile.fingerprint(request(f))
        own.update { it.copy(ssh = it.ssh?.copy(fingerprint = p, busy = false)) }
    }

    fun install() = step { f ->
        val got = Mobile.provision(request(f), object : Installer {
            override fun program(arch: String): ByteArray = getApplication<Application>().assets.open("server/$arch").use { it.readBytes() }
            override fun step(text: String) = own.update { it.copy(ssh = it.ssh?.copy(step = text)) }
        })
        accept(json.decodeFromString(got))
        // the password was needed once and is kept nowhere
        ssh(null)
    }

    private fun step(work: (SshForm) -> Unit) {
        val f = own.value.ssh ?: return
        if (f.busy) return
        ssh(f.copy(busy = true, error = "", step = ""))
        viewModelScope.launch(Dispatchers.IO) {
            runCatching { work(f) }.onFailure { e -> own.update { it.copy(ssh = it.ssh?.copy(busy = false, error = reason(e))) } }
        }
    }

    companion object {
        private val icons = ConcurrentHashMap<String, ImageBitmap>()

        fun cachedIcon(name: String) = icons[name]

        suspend fun icon(app: Application, name: String): ImageBitmap? = icons[name] ?: withContext(Dispatchers.IO) {
            runCatching { app.packageManager.getApplicationIcon(name).toBitmap(132, 132).asImageBitmap() }.getOrNull()?.also { icons[name] = it }
        }

        fun qr(text: String): ImageBitmap? = runCatching {
            val m = QRCodeWriter().encode(text, BarcodeFormat.QR_CODE, 0, 0, mapOf(EncodeHintType.ERROR_CORRECTION to ErrorCorrectionLevel.L, EncodeHintType.MARGIN to 2))
            val px = IntArray(m.width * m.height) { if (m[it % m.width, it / m.width]) 0xFF000000.toInt() else -1 }
            Bitmap.createBitmap(px, m.width, m.height, Bitmap.Config.ARGB_8888).asImageBitmap()
        }.getOrNull()
    }
}

fun bytes(n: Long): String {
    if (n < 1024) return "$n Б"
    var v = n / 1024.0
    for (u in listOf("КБ", "МБ", "ГБ")) {
        if (v < 1000 || u == "ГБ") return (if (v < 10) "%.1f" else "%.0f").format(v) + " " + u
        v /= 1024
    }
    return ""
}

fun rate(n: Long): String {
    val bits = n * 8 / 1e6
    return (if (bits < 10) "%.1f" else "%.0f").format(bits)
}

fun plural(n: Int, one: String, few: String, many: String): String {
    val a = n % 10
    val b = n % 100
    return "$n " + if (a == 1 && b != 11) one else if (a in 2..4 && b !in 12..14) few else many
}
