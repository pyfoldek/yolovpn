package org.pyfold.yolovpn

import android.app.Application
import android.app.Activity
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.ServiceConnection
import android.net.VpnService
import android.os.Bundle
import android.os.IBinder
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.asCoroutineDispatcher
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.launch
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.pyfold.yolo.core.mobile.Mobile
import org.pyfold.yolovpn.tunnel.Firewall
import org.pyfold.yolovpn.tunnel.outside
import org.pyfold.yolovpn.tunnel.placed
import org.pyfold.yolovpn.tunnel.ITunnel
import org.pyfold.yolovpn.tunnel.ITunnelWatcher
import org.pyfold.yolovpn.tunnel.Phase
import org.pyfold.yolovpn.tunnel.Server
import org.pyfold.yolovpn.tunnel.Settings
import org.pyfold.yolovpn.tunnel.Store
import org.pyfold.yolovpn.tunnel.TunnelService
import org.pyfold.yolovpn.tunnel.TunnelState
import org.pyfold.yolovpn.tunnel.json
import java.util.concurrent.Executors

class App : Application() {
    /** Only for the process of the screens: the tunnel has a process and a store of its own. */
    val hub by lazy { Hub(this) }
}

/** What a server of one's own tells about itself, and may change. */
fun JsonObject.isTold() = this["kind"]?.jsonPrimitive?.content in setOf("bridge", "wg", "hy2", "ss")

/** Not made for this phone alone, as the keys of AmneziaWG are. */
fun JsonObject.isShared() = this["kind"]?.jsonPrimitive?.content !in setOf("awg", "wg")

val Context.hub get() = (applicationContext as App).hub

/** The settings and the line to the tunnel. */
class Hub(private val context: Context) {
    private val store = Store(context)
    private val disk = CoroutineScope(SupervisorJob() + Executors.newSingleThreadExecutor().asCoroutineDispatcher())
    private val main = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)

    private val mine = MutableStateFlow(store.load())
    val settings: StateFlow<Settings> = mine
    private val theirs = MutableStateFlow(TunnelState())
    val state: StateFlow<TunnelState> = theirs

    @Volatile
    var tunnel: ITunnel? = null
        private set
    private var bound = 0

    fun change(f: (Settings) -> Settings) {
        val before = mine.value
        val next = f(before)
        if (next == before) return
        mine.value = next
        disk.launch {
            store.save(next)
            if (next.wall != before.wall || next.wall.on && (next.apps != before.apps || next.russian != before.russian || next.rooms != before.rooms)) raise(next)
            // the look is nothing to the tunnel
            if (next.copy(look = before.look) != before) runCatching { tunnel?.reload() }
        }
    }

    /** Words for the user that come from here. */
    val said = MutableStateFlow("")

    init {
        // apps come and go and get other numbers, so the rules are made anew at every start
        disk.launch {
            meet()
            mine.value.let { if (it.wall.on) raise(it) }
        }
    }

    private fun raise(s: Settings) {
        val pm = context.packageManager
        val uid = { p: String -> runCatching { pm.getPackageUid(p, 0) }.getOrNull() }
        val direct = s.copy(apps = s.placed(pm.getInstalledApplications(0).map { it.packageName })).outside().mapNotNull(uid).toSet()
        val r = Firewall.apply(s.wall, android.os.Process.myUid(), direct, uid)
        if (r.ok || !s.wall.on) return
        said.value = "Файрвол не включился: " + r.out.lines().last()
        main.launch { change { it.copy(wall = it.wall.copy(on = false)) } }
    }

    /** The server that comes with the app, for those who have none. Builds without the secret have no such thing. */
    val door: Server? by lazy {
        runCatching {
            val text = context.assets.open("door").use { it.readBytes().decodeToString() }
            json.decodeFromString<List<Server>>(Mobile.importServers(text)).first()
        }.getOrNull()
    }

    private fun meet() {
        val d = door ?: return
        main.launch {
            change { s ->
                val old = s.servers.firstOrNull { it.id == d.id }
                when {
                    // a new version of the app may bring other keys
                    // the keys that this phone has got for itself stay as long as the door is the same
                    old != null && (old.token != d.token || d.links.any { !it.isTold() && it !in old.links }) -> {
                        val own = if (old.token == d.token) old.links.filter { !it.isShared() } else emptyList()
                        s.copy(met = true, servers = s.servers.map { if (it.id == d.id) d.copy(name = it.name, links = d.links + own) else it })
                    }
                    old == null && !s.met -> s.copy(met = true, servers = s.servers.ifEmpty { listOf(d) })
                    else -> s
                }
            }
        }
    }

    private val asked = HashSet<String>()

    /** A server knows the ways past the lists of allowed addresses. They have to be here before they are needed. */
    private fun askBridges(s: TunnelState) {
        for (l in s.core.rooms.values) {
            if (l.state != "on" || !l.session || !asked.add(l.server)) continue
            val t = tunnel
            CoroutineScope(Dispatchers.IO).launch {
                val got = runCatching { json.parseToJsonElement(t!!.bridges(l.server)).jsonObject["bridges"]!!.jsonArray.map { it.jsonObject } }.getOrNull()
                main.launch {
                    if (got == null) asked.remove(l.server) else change { x ->
                        x.copy(servers = x.servers.map { v -> if (v.id == l.server) v.copy(links = v.links.filter { !it.isTold() && (it.isShared() || got.none { g -> g["kind"] == it["kind"] }) } + got) else v })
                    }
                }
            }
        }
    }

    private val watcher = object : ITunnelWatcher.Stub() {
        override fun changed(state: String) {
            val s = json.decodeFromString(TunnelState.serializer(), state)
            main.launch {
                val moved = s.phase != theirs.value.phase
                theirs.value = s
                if (moved) Widget.refresh(context, s.phase)
                askBridges(s)
            }
        }
    }

    private val line = object : ServiceConnection {
        override fun onServiceConnected(name: ComponentName, service: IBinder) {
            val t = ITunnel.Stub.asInterface(service)
            tunnel = t
            runCatching {
                t.watch(watcher)
                theirs.value = json.decodeFromString(TunnelState.serializer(), t.state())
                askBridges(theirs.value)
                Widget.refresh(context, theirs.value.phase)
            }
        }

        override fun onServiceDisconnected(name: ComponentName) {
            tunnel = null
            theirs.value = TunnelState()
            Widget.refresh(context, Phase.OFF)
        }
    }

    fun bind() {
        if (bound++ == 0) context.bindService(Intent(context, TunnelService::class.java), line, Context.BIND_AUTO_CREATE)
    }

    fun unbind() {
        if (--bound == 0) {
            runCatching { tunnel?.unwatch(watcher) }
            tunnel = null
            context.unbindService(line)
        }
    }

    fun start() {
        // what was changed a moment ago has to be on the disk first
        disk.launch { context.startForegroundService(Intent(context, TunnelService::class.java)) }
    }

    fun panic() {
        disk.launch { context.startForegroundService(Intent(context, TunnelService::class.java).setAction(TunnelService.PANIC)) }
    }

    fun stop() {
        context.startService(Intent(context, TunnelService::class.java).setAction(TunnelService.STOP))
    }
}

/** For the tile, the widget and the shortcut: asks for the permission if it is not there yet. */
class SwitchActivity : Activity() {
    private var asked = false
    private val forPanic get() = intent?.getBooleanExtra("panic", false) == true
    private val line = object : ServiceConnection {
        override fun onServiceConnected(name: ComponentName, service: IBinder) {
            val s = runCatching { json.decodeFromString(TunnelState.serializer(), ITunnel.Stub.asInterface(service).state()) }.getOrDefault(TunnelState())
            if (!forPanic && s.phase != Phase.OFF && s.phase != Phase.FAIL) {
                hub.stop()
                done(Phase.OFF)
                return
            }
            val ask = VpnService.prepare(this@SwitchActivity)
            if (ask != null) {
                asked = true
                @Suppress("DEPRECATION")
                startActivityForResult(ask, 1)
            } else {
                begin()
            }
        }

        override fun onServiceDisconnected(name: ComponentName) = Unit
    }

    override fun onCreate(state: Bundle?) {
        super.onCreate(state)
        bindService(Intent(this, TunnelService::class.java), line, BIND_AUTO_CREATE)
    }

    @Deprecated("Deprecated in Java")
    override fun onActivityResult(request: Int, result: Int, data: Intent?) {
        if (result == RESULT_OK) begin() else finish()
    }

    private fun begin() {
        if (forPanic) {
            hub.panic()
            finish()
            return
        }
        if (hub.settings.value.servers.isEmpty()) {
            startActivity(Intent(this, MainActivity::class.java))
            finish()
            return
        }
        hub.start()
        done(Phase.ON)
    }

    private fun done(phase: Phase) {
        Widget.refresh(this, phase)
        finish()
    }

    override fun onDestroy() {
        unbindService(line)
        super.onDestroy()
    }
}
