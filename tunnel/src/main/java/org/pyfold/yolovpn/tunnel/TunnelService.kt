package org.pyfold.yolovpn.tunnel

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Intent
import android.content.IntentFilter
import android.content.Context
import android.content.BroadcastReceiver
import android.content.pm.ServiceInfo
import android.hardware.Sensor
import android.hardware.SensorManager
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.net.VpnService
import android.os.Build
import android.os.Handler
import android.os.HandlerThread
import android.os.IBinder
import java.util.concurrent.Executors
import android.os.ParcelFileDescriptor
import android.os.PowerManager
import android.os.RemoteCallbackList
import android.os.SystemClock
import android.os.VibrationEffect
import android.os.Vibrator
import kotlinx.serialization.json.jsonObject
import org.pyfold.yolo.core.mobile.Engine
import org.pyfold.yolo.core.mobile.Mobile
import org.pyfold.yolo.core.mobile.Platform
import java.io.File
import java.net.InetAddress
import java.net.InetSocketAddress
import java.security.MessageDigest

/**
 * Holds the tun and the core. Everything here happens on one thread of its own, so nothing has to be locked.
 * This app itself is outside of the tunnel, that is how the core reaches the servers.
 */
class TunnelService : VpnService(), Platform {
    private val thread = HandlerThread("tunnel").apply { start() }
    private val work = Handler(thread.looper)
    private val watchers = RemoteCallbackList<ITunnelWatcher>()
    private lateinit var connectivity: ConnectivityManager
    private lateinit var store: Store

    @Volatile private var engine: Engine? = null
    @Volatile private var state = TunnelState()
    private var settings = Settings()
    private var wanted = false
    private var outside: Set<String>? = null
    private var network: Network? = null
    private var watching = false
    private var notified = ""
    private var lessons = ""
    @Volatile private var second: Network? = null
    private var asking = false
    private var panic = false
    private var listening = false
    /** is there while a panic lasts, so that a restart does not end it; holds whether the panic has started the VPN */
    private val mark by lazy { File(noBackupFilesDir, "panic") }
    private val shake = Shake {
        if (getSystemService(PowerManager::class.java).isInteractive) {
            getSystemService(Vibrator::class.java).vibrate(VibrationEffect.createOneShot(250, VibrationEffect.DEFAULT_AMPLITUDE))
            togglePanic()
        }
    }

    override fun onCreate() {
        super.onCreate()
        store = Store(this)
        panic = mark.exists()
        connectivity = getSystemService(ConnectivityManager::class.java)
        getSystemService(NotificationManager::class.java).createNotificationChannel(
            NotificationChannel(CHANNEL, "Состояние VPN", NotificationManager.IMPORTANCE_LOW).apply { setShowBadge(false) },
        )
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == STOP) {
            work.post { stop() }
            return START_NOT_STICKY
        }
        foreground()
        if (intent?.action == PANIC) {
            work.post { togglePanic() }
            return START_STICKY
        }
        work.post { start() }
        return START_STICKY
    }

    private fun foreground() {
        val n = notification("Ищу маршрут")
        if (Build.VERSION.SDK_INT >= 34) {
            startForeground(1, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_SYSTEM_EXEMPTED)
        } else {
            startForeground(1, n)
        }
    }

    private fun start() {
        wanted = true
        settings = load()
        // a panic only cuts off, it needs no server
        if (settings.servers.isEmpty() && !panic) return fail("Добавь сервер")
        state = state.copy(panic = panic)
        if (prepare(this) != null) return fail("Нет разрешения на VPN")
        if (!watching) {
            watching = true
            look()
            lessons = store.lessons()
            connectivity.registerDefaultNetworkCallback(networks, work)
        }
        apply()
    }

    /** The settings with every app in its room, also those that are there by themselves. */
    private fun load(): Settings {
        val s = store.load()
        return s.copy(apps = s.placed(packageManager.getInstalledApplications(0).map { it.packageName }))
    }

    private fun togglePanic() {
        val started = panic && runCatching { mark.readText() }.getOrNull() == "started"
        panic = !panic
        if (panic) mark.writeText(if (wanted) "" else "started") else mark.delete()
        when {
            !wanted && panic -> start()
            !wanted || !panic && started -> stop()
            else -> {
                set(state.copy(panic = panic))
                apply()
            }
        }
    }

    private fun listen() {
        val need = wanted && settings.shake
        if (need == listening) return
        listening = need
        val sensors = getSystemService(SensorManager::class.java)
        if (need) {
            sensors.getDefaultSensor(Sensor.TYPE_ACCELEROMETER)?.let { sensors.registerListener(shake, it, SensorManager.SENSOR_DELAY_UI, work) }
        } else {
            sensors.unregisterListener(shake)
        }
    }

    /** Brings what runs in line with the settings and the network. */
    private fun apply() {
        if (!wanted) return
        askSecond()
        listen()
        tether()
        if (paused()) {
            closeEngine()
            shareAgain()
            return set(state.copy(phase = Phase.PAUSED, error = "", since = 0, core = CoreState()))
        }
        val lockdown = isLockdownEnabled
        // under lockdown the system cuts off what is outside of the tunnel, so the core carries the direct room itself
        val out = if (lockdown) emptySet() else settings.outside(panic)
        val known = runCatching { json.parseToJsonElement(lessons).jsonObject }.getOrNull()
        val config = settings.toCore(place(), known, panic, ::uid)
        try {
            val running = engine
            if (running == null || out != outside) {
                val fd = tun(out) ?: return fail("Система не дала открыть VPN")
                if (running == null) {
                    engine = Mobile.start(fd.detachFd(), config, this).also { it.setSecond(second != null) }
                } else {
                    running.update(config)
                    running.attach(fd.detachFd())
                }
                outside = out
                shareAgain()
            } else {
                running.update(config)
            }
        } catch (e: Exception) {
            closeEngine()
            return fail(e.message ?: "Ошибка ядра")
        }
        set(state.copy(error = "", since = if (state.since == 0L) SystemClock.elapsedRealtime() else state.since, lockdown = lockdown, alwaysOn = isAlwaysOn))
        refresh()
    }

    private fun tun(out: Set<String>): ParcelFileDescriptor? {
        val b = Builder()
            .setSession("YoloVPN")
            .setMtu(9000)
            .addAddress("172.19.0.1", 30)
            .addRoute("0.0.0.0", 0)
            // without an address of IPv6 the system refuses it, so nothing goes past the tunnel that way
            .addDnsServer("172.19.0.2")
            .setMetered(false)
            .addDisallowedApplication(packageName)
        packageManager.getLaunchIntentForPackage(packageName)?.let {
            b.setConfigureIntent(PendingIntent.getActivity(this, 0, it, PendingIntent.FLAG_IMMUTABLE))
        }
        for (p in out) runCatching { b.addDisallowedApplication(p) }
        return b.establish()
    }

    private fun uid(name: String): Int? = runCatching { packageManager.getPackageUid(name, 0) }.getOrNull()

    private fun paused(): Boolean {
        if (panic || state.lockdown) return false
        return settings.pauseOnMobile && state.network == "mobile" ||
            state.networkPrint.isNotEmpty() && settings.trusted.any { it.print == state.networkPrint }
    }

    private fun closeEngine() {
        engine?.stop()
        engine = null
        outside = null
    }

    private fun stop() {
        wanted = false
        if (watching) {
            connectivity.unregisterNetworkCallback(networks)
            watching = false
            network = null
        }
        askSecond()
        listen()
        tether()
        // turning the VPN off ends a panic too
        panic = false
        mark.delete()
        closeEngine()
        set(TunnelState())
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    private fun fail(text: String) {
        panic = false
        mark.delete()
        closeEngine()
        set(state.copy(phase = Phase.FAIL, error = text, since = 0, core = CoreState()))
        wanted = false
        askSecond()
        listen()
        tether()
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    override fun onRevoke() {
        work.post { stop() }
    }

    override fun onDestroy() {
        work.post {
            if (watching) connectivity.unregisterNetworkCallback(networks)
            watching = false
            wanted = false
            askSecond()
            listen()
            tether()
            rooter.shutdown()
            closeEngine()
            thread.quitSafely()
        }
        super.onDestroy()
    }

    // --- network

    private val networks = object : ConnectivityManager.NetworkCallback() {
        override fun onCapabilitiesChanged(n: Network, c: NetworkCapabilities) {
            val kind = when {
                c.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) -> "wifi"
                c.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) -> "mobile"
                else -> "other"
            }
            if (kind != state.network) moved(kind, if (kind == "wifi") state.networkPrint else "")
            if (n != network) {
                if (network != null) engine?.networkChanged()
                network = n
            }
        }

        override fun onLinkPropertiesChanged(n: Network, p: LinkProperties) {
            val c = connectivity.getNetworkCapabilities(n)
            val print = if (c?.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) == true) print(p) else ""
            if (print != state.networkPrint) moved(state.network, print)
        }

        override fun onLost(n: Network) {
            moved("", "")
        }
    }

    private fun moved(kind: String, print: String) {
        val before = paused()
        set(state.copy(network = kind, networkPrint = print))
        engine?.setNetwork(place())
        askSecond()
        if (paused() != before) apply()
    }

    /** The name under which it is remembered what works in the network of now. */
    private fun place() = state.networkPrint.ifEmpty { if (state.network == "mobile") "mobile" else "" }

    /** Looks at the network before the first callback, so that the first try is already the right one. */
    private fun look() {
        val n = connectivity.activeNetwork ?: return
        val c = connectivity.getNetworkCapabilities(n) ?: return
        val wifi = c.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)
        val kind = if (wifi) "wifi" else if (c.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR)) "mobile" else "other"
        val print = if (wifi) connectivity.getLinkProperties(n)?.let { print(it) }.orEmpty() else ""
        state = state.copy(network = kind, networkPrint = print)
    }

    // --- the second network

    private val mobile = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(n: Network) {
            if (!asking) return
            second = n
            engine?.setSecond(true)
        }

        override fun onLost(n: Network) {
            if (n != second) return
            second = null
            engine?.setSecond(false)
        }
    }

    /** Keeps the mobile network awake next to Wi-Fi, only while that is wanted. */
    private fun askSecond() {
        val need = wanted && settings.twin != "off" && state.network == "wifi" && !paused()
        if (need == asking) return
        asking = need
        if (need) {
            val r = NetworkRequest.Builder().addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET).addTransportType(NetworkCapabilities.TRANSPORT_CELLULAR).build()
            runCatching { connectivity.requestNetwork(r, mobile, work) }.onFailure { asking = false }
        } else {
            runCatching { connectivity.unregisterNetworkCallback(mobile) }
            second = null
            engine?.setSecond(false)
        }
    }

    override fun bindSecond(fd: Int): Boolean {
        val n = second ?: return false
        return runCatching { ParcelFileDescriptor.fromFd(fd).use { n.bindSocket(it.fileDescriptor) } }.isSuccess
    }

    /** What is the same in one Wi-Fi and different in others: the router with its own IPv6 address, the DNS, the domain. */
    private fun print(p: LinkProperties): String {
        val gateways = p.routes.filter { it.isDefaultRoute }.mapNotNull { it.gateway?.hostAddress?.substringBefore('%') }.sorted()
        if (gateways.isEmpty()) return ""
        val dns = p.dnsServers.mapNotNull { it.hostAddress?.substringBefore('%') }.sorted()
        val text = (gateways + "|" + dns + "|" + p.domains.orEmpty()).joinToString(",")
        val hash = MessageDigest.getInstance("SHA-256").digest(text.toByteArray())
        return hash.take(12).joinToString("") { "%02x".format(it) }
    }

    // --- core

    override fun ownerUID(proto: Int, src: String, srcPort: Int, dst: String, dstPort: Int): Int = try {
        connectivity.getConnectionOwnerUid(
            proto,
            InetSocketAddress(InetAddress.getByName(src), srcPort),
            InetSocketAddress(InetAddress.getByName(dst), dstPort),
        )
    } catch (e: Exception) {
        -1
    }

    override fun changed() {
        work.post { refresh() }
    }

    private fun refresh() {
        val e = engine ?: return
        val core = json.decodeFromString(CoreState.serializer(), e.state())
        val home = core.rooms[settings.home]
        val phase = if (panic) Phase.ON else when (home?.state) {
            "on" -> Phase.ON
            "fail" -> Phase.FAIL
            else -> Phase.SEARCH
        }
        set(state.copy(phase = phase, error = home?.error.orEmpty(), core = core))
        if (phase == Phase.ON) {
            val l = e.learned()
            if (l != lessons) {
                lessons = l
                store.lessons(l)
            }
        }
    }

    private fun set(s: TunnelState) {
        if (s == state) return
        state = s
        val text = json.encodeToString(TunnelState.serializer(), s)
        val n = watchers.beginBroadcast()
        for (i in 0 until n) runCatching { watchers.getBroadcastItem(i).changed(text) }
        watchers.finishBroadcast()
        if (wanted) notify(s)
    }

    private fun notify(s: TunnelState) {
        val link = s.core.rooms[settings.home]
        val text = if (s.panic) "Паника: сеть отрезана" else when (s.phase) {
            Phase.ON -> if (settings.hideNotification) "Защищено" else {
                val name = settings.servers.firstOrNull { it.id == link?.server }?.name.orEmpty()
                "$name · ${when (link?.kind) { "awg" -> "AmneziaWG"; "call" -> "Под звонок"; "bridge" -> "Обход"; else -> "Xray" }}"
            }
            Phase.PAUSED -> "На паузе в этой сети"
            Phase.FAIL -> "Нет маршрута, трафик VPN остановлен"
            else -> "Ищу маршрут"
        }
        if (text == notified) return
        notified = text
        getSystemService(NotificationManager::class.java).notify(1, notification(text))
    }

    private fun notification(text: String): Notification {
        val open = packageManager.getLaunchIntentForPackage(packageName)
        val stop = Intent(this, TunnelService::class.java).setAction(STOP)
        return Notification.Builder(this, CHANNEL)
            .setSmallIcon(R.drawable.ic_status)
            .setContentTitle("YoloVPN")
            .setContentText(text)
            .setOngoing(true)
            .setShowWhen(false)
            .setVisibility(Notification.VISIBILITY_SECRET)
            .apply { if (open != null) setContentIntent(PendingIntent.getActivity(this@TunnelService, 0, open, PendingIntent.FLAG_IMMUTABLE)) }
            .addAction(Notification.Action.Builder(null, "Отключить", PendingIntent.getService(this, 1, stop, PendingIntent.FLAG_IMMUTABLE)).build())
            .addAction(Notification.Action.Builder(null, if (panic) "Вернуть сеть" else "Паника", PendingIntent.getService(this, 2, Intent(this, TunnelService::class.java).setAction(PANIC), PendingIntent.FLAG_IMMUTABLE)).build())
            .build()
    }

    // --- the access point

    private val rooter = Executors.newSingleThreadExecutor()
    private var tethering = false
    private var tethered = emptyList<String>()
    /** what the rules are made for, only for the thread of root */
    private var sharing = false

    private val tethers = object : BroadcastReceiver() {
        override fun onReceive(context: Context, intent: Intent) {
            val now = intent.getStringArrayListExtra("tetherArray").orEmpty().sorted()
            if (now == tethered) return
            tethered = now
            shareAgain()
        }
    }

    /** Listens for the access point while the VPN is on and shared. */
    private fun tether() {
        val need = wanted && settings.share
        if (need == tethering) return
        tethering = need
        if (need) {
            val f = IntentFilter("android.net.conn.TETHER_STATE_CHANGED")
            if (Build.VERSION.SDK_INT >= 33) registerReceiver(tethers, f, null, work, RECEIVER_EXPORTED) else registerReceiver(tethers, f, null, work)
        } else {
            unregisterReceiver(tethers)
            tethered = emptyList()
            shareAgain()
        }
    }

    /** The rules name the tun, so they are made anew with every new one. */
    private fun shareAgain() {
        val devices = if (tethering && engine != null) tethered else emptyList()
        rooter.execute {
            if (devices.isEmpty() && !sharing) return@execute
            val r = if (devices.isEmpty()) Share.off() else Share.on(devices, "172.19.0.2")
            if (!r.ok) Share.off()
            sharing = devices.isNotEmpty() && r.ok
            val text = if (devices.isEmpty()) "" else if (r.ok) "Точка доступа идёт через VPN" else "Раздать не вышло: " + r.out.lines().last()
            work.post { if (wanted) set(state.copy(shared = text)) }
        }
    }

    // --- screens

    override fun onBind(intent: Intent?): IBinder? = if (intent?.action == SERVICE_INTERFACE) super.onBind(intent) else binder

    private val binder = object : ITunnel.Stub() {
        override fun state(): String {
            val e = engine
            val s = state
            // the counters are read when somebody looks, not on a timer
            val core = if (e != null) json.decodeFromString(CoreState.serializer(), e.state()) else s.core
            return json.encodeToString(TunnelState.serializer(), s.copy(core = core))
        }

        // as large as a transaction may be
        override fun flows(): String {
            val e = engine ?: return "[]"
            val all = json.decodeFromString<List<Flow>>(e.flows())
            return json.encodeToString(all.take(400))
        }

        override fun clearFlows() {
            engine?.clearFlows()
        }

        override fun check(): String = engine?.check() ?: "{}"

        override fun guests(server: String, request: String): String = engine?.guests(server, request) ?: "{\"error\":\"Включи VPN\"}"

        override fun bridges(server: String): String = engine?.bridges(server) ?: "{}"

        override fun reload() {
            work.post {
                if (wanted) {
                    settings = load()
                    if (settings.servers.isEmpty() && !panic) fail("Добавь сервер") else apply()
                }
            }
        }

        override fun watch(w: ITunnelWatcher) {
            watchers.register(w)
        }

        override fun unwatch(w: ITunnelWatcher) {
            watchers.unregister(w)
        }
    }

    companion object {
        const val STOP = "org.pyfold.yolovpn.STOP"
        const val PANIC = "org.pyfold.yolovpn.PANIC"
        private const val CHANNEL = "tunnel"
    }
}
