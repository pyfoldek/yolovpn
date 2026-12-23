package org.pyfold.yolovpn

import android.app.WallpaperManager
import android.content.ComponentName
import android.content.Intent
import android.content.pm.PackageManager
import android.net.VpnService
import android.os.Build
import android.os.Bundle
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.activity.viewModels
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.graphics.Color
import androidx.core.net.toUri
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.journeyapps.barcodescanner.ScanContract
import com.journeyapps.barcodescanner.ScanOptions
import org.pyfold.yolovpn.design.Form
import org.pyfold.yolovpn.design.YoloTheme
import org.pyfold.yolovpn.tunnel.Look
import org.pyfold.yolovpn.tunnel.Phase

class MainActivity : ComponentActivity() {
    private val model: Model by viewModels()
    private var forPanic = false
    private var pendingImport by mutableStateOf<String?>(null)

    private val permission = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) {
        if (it.resultCode == RESULT_OK) go() else model.say("Без разрешения VPN не включится")
    }
    private val notifications = registerForActivityResult(ActivityResultContracts.RequestPermission()) { connect() }
    private val scan = registerForActivityResult(ScanContract()) { r -> r.contents?.let(model::import) }
    private val file = registerForActivityResult(ActivityResultContracts.OpenDocument()) { it?.let(model::importFile) }

    override fun onCreate(state: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(state)
        if (state == null) receive(intent)
        setContent {
            val ui by model.ui.collectAsStateWithLifecycle()
            val look = ui.settings.look
            val dark = when (look.theme) {
                "dark" -> true
                "light" -> false
                else -> isSystemInDarkTheme()
            }
            LaunchedEffect(dark) {
                val style = if (dark) SystemBarStyle.dark(0) else SystemBarStyle.light(0, 0)
                enableEdgeToEdge(style, style)
            }
            LaunchedEffect(ui.settings.secureScreen) {
                if (ui.settings.secureScreen) window.addFlags(WindowManager.LayoutParams.FLAG_SECURE) else window.clearFlags(WindowManager.LayoutParams.FLAG_SECURE)
            }
            LookTheme(look, dark) {
                Screens(ui, model, pendingImport, { pendingImport = null }, remember { Doors() })
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        receive(intent)
    }

    /** A link from outside is shown first: any page could have opened it. */
    private fun receive(i: Intent?) {
        if (i?.action == Intent.ACTION_VIEW) pendingImport = i.dataString
    }

    override fun onStart() {
        super.onStart()
        hub.bind()
    }

    override fun onStop() {
        hub.unbind()
        super.onStop()
    }

    private fun connect() {
        val ask = VpnService.prepare(this)
        if (ask != null) permission.launch(ask) else go()
    }

    private fun go() {
        if (forPanic) model.panic() else model.start()
        forPanic = false
    }

    /** What the screens ask of the system. */
    inner class Doors : Outside {
        override fun panic() {
            forPanic = true
            connect()
        }

        override fun power() {
            forPanic = false
            val phase = model.ui.value.tunnel.phase
            if (phase != Phase.OFF && phase != Phase.FAIL) return model.stop()
            // a failure of the route leaves the tunnel up, then the button closes it
            if (phase == Phase.FAIL && model.ui.value.tunnel.since > 0) return model.stop()
            if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission(NOTIFY) != PackageManager.PERMISSION_GRANTED && !shouldShowRequestPermissionRationale(NOTIFY)) {
                notifications.launch(NOTIFY)
            } else {
                connect()
            }
        }

        override fun scan() = scan.launch(ScanOptions().setDesiredBarcodeFormats(ScanOptions.QR_CODE).setBeepEnabled(false).setOrientationLocked(false).setPrompt("Наведи на QR-код"))
        override fun file() = file.launch(arrayOf("*/*"))
        override fun vpnSettings() = open(Intent(android.provider.Settings.ACTION_VPN_SETTINGS))
        override fun web(url: String) = open(Intent(Intent.ACTION_VIEW, url.toUri()))
        override fun share(text: String) = open(Intent.createChooser(Intent(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_TEXT, text), null))

        private fun open(i: Intent) {
            runCatching { startActivity(i) }.onFailure { model.say("Не удалось открыть") }
        }

        override fun icon(name: String) {
            for (n in Outside.icons.map { it.first }) {
                val on = n == name
                packageManager.setComponentEnabledSetting(
                    ComponentName(packageName, "org.pyfold.yolovpn.Icon$n"),
                    if (on) PackageManager.COMPONENT_ENABLED_STATE_ENABLED else PackageManager.COMPONENT_ENABLED_STATE_DISABLED,
                    PackageManager.DONT_KILL_APP,
                )
            }
        }
    }

    private companion object {
        const val NOTIFY = "android.permission.POST_NOTIFICATIONS"
    }
}

interface Outside {
    fun power()
    fun panic()
    fun scan()
    fun file()
    fun vpnSettings()
    fun web(url: String)
    fun share(text: String)
    fun icon(name: String)

    companion object {
        val icons = listOf("Violet" to 0xFF4F378B, "Black" to 0xFF000000, "Blue" to 0xFF00497D, "Green" to 0xFF00513A)
    }
}

@Composable
fun LookTheme(look: Look, dark: Boolean, content: @Composable () -> Unit) {
    val context = androidx.compose.ui.platform.LocalContext.current
    val seed = remember(look.seed, look.wallpaper) {
        val wall = if (look.wallpaper) runCatching { WallpaperManager.getInstance(context).getWallpaperColors(WallpaperManager.FLAG_SYSTEM)?.primaryColor?.toArgb() }.getOrNull() else null
        Color(wall ?: look.seed)
    }
    YoloTheme(seed, dark, look.amoled, Form(look.corners, look.density), content)
}
