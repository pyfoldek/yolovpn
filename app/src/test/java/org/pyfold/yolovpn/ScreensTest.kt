package org.pyfold.yolovpn

import android.graphics.Bitmap
import android.graphics.Canvas
import android.os.Build
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.ViewRootForTest
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onRoot
import org.junit.After
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.pyfold.yolovpn.tunnel.Checkup
import org.pyfold.yolovpn.tunnel.CoreState
import org.pyfold.yolovpn.tunnel.Flow
import org.pyfold.yolovpn.tunnel.LinkState
import org.pyfold.yolovpn.tunnel.Look
import org.pyfold.yolovpn.tunnel.Phase
import org.pyfold.yolovpn.tunnel.Server
import org.pyfold.yolovpn.tunnel.Settings
import org.pyfold.yolovpn.tunnel.Trace
import org.pyfold.yolovpn.tunnel.TunnelState
import org.pyfold.yolovpn.tunnel.json
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import org.robolectric.shadows.ShadowBuild
import java.io.File

/** Draws the screens to `build/screens`, to look at them without a phone. */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], application = android.app.Application::class, qualifiers = "ru-rRU-w411dp-h891dp-night-420dpi")
class ScreensTest {
    @get:Rule
    val rule = createComposeRule()
    private val real = Build.FINGERPRINT

    @Before
    fun before() = ShadowBuild.setFingerprint("screens")

    @After
    fun after() = ShadowBuild.setFingerprint(real)

    private val both = json.decodeFromString<Server>("""{"id":"a","name":"Мой сервер","links":[{"kind":"awg"},{"kind":"xray"}]}""")
    private val second = json.decodeFromString<Server>("""{"id":"b","name":"Хельсинки","links":[{"kind":"awg"}]}""")
    private val apps = listOf("Банк" to "bank", "Браузер" to "browser", "Видео" to "video", "Калькулятор" to "calc", "Карты" to "maps", "Почта" to "mail")
        .mapIndexed { i, (t, n) -> AppInfo(n, t, 10100 + i, false) }
    private val now = 1L
    private val ui = Ui(
        Settings(servers = listOf(both, second), apps = mapOf("bank" to "direct", "calc" to "deaf", "mail" to "quiet", "browser" to "quiet")),
        TunnelState(Phase.ON, since = 1, core = CoreState(mapOf("fast" to LinkState("a", "awg", 42, "on", pings = mapOf("a/awg" to 42, "a/xray" to 51, "b/awg" to 67)), "quiet" to LinkState("b", "awg", 88, "on")))),
        Speed(2_300_000, 11_800_000, List(48) { (6_000_000 + 5_000_000 * kotlin.math.sin(it / 4.0) + it * 40_000).toLong() }, CoreState(up = 48_000_000, down = 1_320_000_000)),
        apps,
        listOf(
            Flow(10102, "video.example.com", "fast", 900_000, 340_000_000, 12, false, 9), Flow(10102, "app-measurement.com", "fast", 0, 0, 31, true, 8),
            Flow(10102, "mc.yandex.ru", "fast", 0, 0, 7, true, 7), Flow(10101, "news.example.org", "quiet", 40_000, 2_100_000, 4, false, 6), Flow(1000, "time.android.com", "fast", 90, 90, 1, false, 5),
        ),
        Checkup(Trace("193.33.167.81", "DE"), Trace("198.51.100.4", "RU"), true, true),
    )

    private val outside = object : Outside {
        override fun panic() = Unit
        override fun power() = Unit
        override fun scan() = Unit
        override fun file() = Unit
        override fun vpnSettings() = Unit
        override fun web(url: String) = Unit
        override fun share(text: String) = Unit
        override fun icon(name: String) = Unit
    }

    private fun shoot(name: String, look: Look = Look(), dark: Boolean = System.getenv("LIGHT") == null, tab: Tab? = null, content: @Composable () -> Unit) {
        rule.mainClock.autoAdvance = false
        rule.setContent {
            LookTheme(look, dark) {
                Frame {
                    content()
                    if (tab != null) Box(Modifier.align(Alignment.BottomCenter)) { Dock(tab) {} }
                }
            }
        }
        rule.mainClock.advanceTimeBy(2500)
        val view = (rule.onRoot().fetchSemanticsNode().root as ViewRootForTest).view
        val b = Bitmap.createBitmap(view.width, view.height, Bitmap.Config.ARGB_8888)
        rule.runOnUiThread { view.draw(Canvas(b)) }
        File("build/screens").apply { mkdirs() }.resolve("$name.png").outputStream().use { b.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    @Composable
    private fun Home(u: Ui) = HomeScreen(u, {}, {}, {}, {}, {})

    @Test fun homeOn() = shoot("1-home-on", tab = Tab.HOME) { Home(ui) }
    @Test fun homeOff() = shoot("2-home-off", tab = Tab.HOME) { Home(ui.copy(tunnel = TunnelState(), speed = Speed())) }
    @Test fun homeLight() = shoot("3-home-light", Look(seed = 0xFF00897B.toInt(), figure = "clover"), false, Tab.HOME) { Home(ui.copy(settings = ui.settings.copy(look = Look(figure = "clover")))) }
    private fun calm(f: () -> Unit) {
        val app = org.robolectric.RuntimeEnvironment.getApplication()
        org.pyfold.yolovpn.design.Design.choose(app, true)
        try { f() } finally { org.pyfold.yolovpn.design.Design.choose(app, false) }
    }

    @Test fun homeCalm() = calm { shoot("12-home-material", tab = Tab.HOME) { Home(ui) } }
    @Test fun homeCalmLight() = calm { shoot("13-home-material-light", dark = false, tab = Tab.HOME) { Home(ui) } }
    @Test fun lookCalm() = calm { shoot("14-look-material") { LookScreen(ui.settings, {}, outside, {}) } }
    @Test fun roomsCalm() = calm { shoot("15-rooms-material", dark = false, tab = Tab.ROOMS) { RoomsScreen(ui, { _, _ -> }) {} } }
    @Test fun rooms() = shoot("4-rooms", tab = Tab.ROOMS) { RoomsScreen(ui, { _, _ -> }) {} }
    @Test fun xray() = shoot("5-xray", tab = Tab.XRAY) { XrayScreen(ui, {}) { _, _ -> } }
    @Test fun servers() = shoot("6-servers", tab = Tab.SERVERS) { ServerList(ui, {}, {}, {}) }
    @Test fun serversEmpty() = shoot("7-servers-empty", Look(seed = 0xFFD8572A.toInt(), amoled = true), tab = Tab.SERVERS) { ServerList(Ui(), {}, {}, {}) }
    @Test fun settings() = shoot("8-settings") { SettingsScreen(ui, {}, {}) }
    @Test fun look() = shoot("9-look") { LookScreen(ui.settings, {}, outside, {}) }
    @Test fun check() = shoot("10-check") { Box(Modifier.fillMaxSize().background(MaterialTheme.colorScheme.surfaceContainerLow)) { SheetBody("Проверка утечек") { CheckReport(ui, {}, {}) } } }
    @Test fun ssh() = shoot("11-ssh") { Box(Modifier.fillMaxSize().background(MaterialTheme.colorScheme.surfaceContainerLow)) { SheetBody("Свой сервер") { SshBody(SshForm(), {}, {}, {}) } } }
}
