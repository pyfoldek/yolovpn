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
import org.pyfold.yolovpn.tunnel.ITunnel
import org.pyfold.yolovpn.tunnel.ITunnelWatcher
import org.pyfold.yolovpn.tunnel.Phase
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
            // the look is nothing to the tunnel
            if (next.copy(look = before.look) != before) runCatching { tunnel?.reload() }
        }
    }

    private val watcher = object : ITunnelWatcher.Stub() {
        override fun changed(state: String) {
            val s = json.decodeFromString(TunnelState.serializer(), state)
            main.launch {
                val moved = s.phase != theirs.value.phase
                theirs.value = s
                if (moved) Widget.refresh(context, s.phase)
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
