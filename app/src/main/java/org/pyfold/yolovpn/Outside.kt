package org.pyfold.yolovpn

import org.pyfold.yolovpn.design.Design
import android.app.PendingIntent
import android.appwidget.AppWidgetManager
import android.appwidget.AppWidgetProvider
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.res.ColorStateList
import android.content.res.Configuration
import android.os.Build
import android.service.quicksettings.Tile
import android.widget.RemoteViews
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.toArgb
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import org.pyfold.yolovpn.design.scheme
import org.pyfold.yolovpn.tunnel.Phase

fun Phase.title() = when (this) {
    Phase.OFF -> "Отключено"
    Phase.SEARCH -> "Ищу маршрут"
    Phase.ON -> "Защищено"
    Phase.PAUSED -> "Пауза"
    Phase.FAIL -> "Нет маршрута"
}

class TileService : android.service.quicksettings.TileService() {
    private var scope: CoroutineScope? = null

    override fun onStartListening() {
        hub.bind()
        scope = CoroutineScope(Job() + Dispatchers.Main).also { s ->
            s.launch {
                hub.state.collect {
                    val t = qsTile ?: return@collect
                    t.state = if (it.phase == Phase.OFF || it.phase == Phase.FAIL) Tile.STATE_INACTIVE else Tile.STATE_ACTIVE
                    t.subtitle = it.phase.title()
                    t.updateTile()
                }
            }
        }
    }

    override fun onStopListening() {
        scope?.cancel()
        if (scope != null) hub.unbind()
        scope = null
    }

    override fun onClick() = unlockAndRun {
        val i = Intent(this, SwitchActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        if (Build.VERSION.SDK_INT >= 34) {
            startActivityAndCollapse(PendingIntent.getActivity(this, 0, i, PendingIntent.FLAG_IMMUTABLE))
        } else {
            @Suppress("DEPRECATION", "StartActivityAndCollapseDeprecated")
            startActivityAndCollapse(i)
        }
    }
}

class PanicTile : android.service.quicksettings.TileService() {
    private var scope: CoroutineScope? = null

    override fun onStartListening() {
        hub.bind()
        scope = CoroutineScope(Job() + Dispatchers.Main).also { s ->
            s.launch {
                hub.state.collect {
                    val t = qsTile ?: return@collect
                    t.state = if (it.panic) Tile.STATE_ACTIVE else Tile.STATE_INACTIVE
                    t.subtitle = if (it.panic) "Сеть отрезана" else "Отрезать сеть"
                    t.updateTile()
                }
            }
        }
    }

    override fun onStopListening() {
        scope?.cancel()
        if (scope != null) hub.unbind()
        scope = null
    }

    override fun onClick() = unlockAndRun {
        val i = Intent(this, SwitchActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK).putExtra("panic", true)
        if (Build.VERSION.SDK_INT >= 34) {
            startActivityAndCollapse(PendingIntent.getActivity(this, 3, i, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT))
        } else {
            @Suppress("DEPRECATION", "StartActivityAndCollapseDeprecated")
            startActivityAndCollapse(i)
        }
    }
}

class Widget : AppWidgetProvider() {
    override fun onUpdate(context: Context, manager: AppWidgetManager, ids: IntArray) {
        refresh(context, context.hub.state.value.phase)
    }

    companion object {
        fun refresh(context: Context, phase: Phase) {
            val manager = AppWidgetManager.getInstance(context) ?: return
            val ids = manager.getAppWidgetIds(ComponentName(context, Widget::class.java))
            if (ids.isEmpty()) return
            Design.load(context)
            val look = context.hub.settings.value.look
            val dark = context.resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK == Configuration.UI_MODE_NIGHT_YES
            val c = scheme(Color(look.seed), dark, false)
            val on = phase == Phase.ON || phase == Phase.SEARCH
            val back = if (on) c.primaryContainer else c.surfaceContainerHigh
            val ink = (if (on) c.onPrimaryContainer else c.onSurface).toArgb()
            val v = RemoteViews(context.packageName, R.layout.widget)
            if (Build.VERSION.SDK_INT >= 31) {
                v.setColorStateList(R.id.root, "setBackgroundTintList", ColorStateList.valueOf(back.toArgb()))
                v.setTextColor(R.id.title, ink)
                v.setTextColor(R.id.text, ink)
                v.setInt(R.id.icon, "setColorFilter", ink)
            } else {
                // the back stays white there
                v.setTextColor(R.id.title, 0xFF1D1B20.toInt())
                v.setTextColor(R.id.text, 0xFF1D1B20.toInt())
                v.setInt(R.id.icon, "setColorFilter", if (on) scheme(Color(look.seed), false, false).primary.toArgb() else 0xFF79747E.toInt())
            }
            v.setTextViewText(R.id.title, "YoloVPN")
            v.setTextViewText(R.id.text, phase.title())
            val i = Intent(context, SwitchActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            v.setOnClickPendingIntent(R.id.root, PendingIntent.getActivity(context, 2, i, PendingIntent.FLAG_IMMUTABLE))
            manager.updateAppWidget(ids, v)
        }
    }
}
