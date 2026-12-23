package org.pyfold.yolovpn.tunnel

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Intent
import android.content.pm.ServiceInfo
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
import android.os.ParcelFileDescriptor
import android.os.RemoteCallbackList
import android.os.SystemClock
import kotlinx.serialization.json.jsonObject
import org.pyfold.yolo.core.mobile.Engine
import org.pyfold.yolo.core.mobile.Mobile
import org.pyfold.yolo.core.mobile.Platform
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

    override fun onCreate() {
        super.onCreate()
        store = Store(this)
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
        settings = store.load()
        if (settings.servers.isEmpty()) return fail("Добавь сервер")
        if (prepare(this) != null) return fail("Нет разрешения на VPN")
        if (!watching) {
            watching = true
            look()
            lessons = store.lessons()
            connectivity.registerDefaultNetworkCallback(networks, work)
        }
        apply()
    }

    /** Brings what runs in line with the settings and the network. */
    private fun apply() {
        if (!wanted) return
        askSecond()
        if (paused()) {
            closeEngine()
            return set(state.copy(phase = Phase.PAUSED, error = "", since = 0, core = CoreState()))
        }
        val lockdown = isLockdownEnabled
        // under lockdown the system cuts off what is outside of the tunnel, so the core carries the direct room itself
        val out = if (lockdown) emptySet() else settings.outside()
        val known = runCatching { json.parseToJsonElement(lessons).jsonObject }.getOrNull()
        val config = settings.toCore(place(), known, ::uid)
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
        if (state.lockdown) return false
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
        closeEngine()
        set(TunnelState())
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    private fun fail(text: String) {
        closeEngine()
        set(state.copy(phase = Phase.FAIL, error = text, since = 0, core = CoreState()))
        wanted = false
        askSecond()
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
        val phase = when (home?.state) {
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
        val text = when (s.phase) {
            Phase.ON -> if (settings.hideNotification) "Защищено" else {
                val name = settings.servers.firstOrNull { it.id == link?.server }?.name.orEmpty()
                "$name · ${if (link?.kind == "awg") "AmneziaWG" else "Xray"}"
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
            .build()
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

        override fun reload() {
            work.post {
                if (wanted) {
                    settings = store.load()
                    if (settings.servers.isEmpty()) fail("Добавь сервер") else apply()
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
        private const val CHANNEL = "tunnel"
    }
}
