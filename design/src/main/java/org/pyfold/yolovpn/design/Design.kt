package org.pyfold.yolovpn.design

import android.content.Context
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.material3.ColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import java.util.Locale

/** Which of the two looks the app wears: neobrutalism or the Material it had before. */
object Design {
    var material by mutableStateOf(false)
        private set

    /** The colours on the screen now, for parts that are not composable. */
    internal var colors by mutableStateOf<ColorScheme?>(null)
    private var read = false

    private fun prefs(context: Context) = context.getSharedPreferences("yolo_design", Context.MODE_PRIVATE)

    /** Reads the choice once. Whatever draws without YoloTheme, like a widget, calls it first. */
    fun load(context: Context) {
        if (read) return
        read = true
        material = prefs(context).getBoolean("material", false)
    }

    fun choose(context: Context, on: Boolean) {
        read = true
        material = on
        prefs(context).edit().putBoolean("material", on).apply()
    }

    internal fun pick(bright: Color, calm: ColorScheme.() -> Color): Color = if (material) colors?.calm() ?: bright else bright
}

/** The choice between the two looks, for the page about appearance. */
@Composable
fun DesignGroup(modifier: Modifier = Modifier) {
    val context = LocalContext.current
    val ru = Locale.getDefault().language == "ru"
    Group(modifier, if (ru) "Дизайн" else "Design") {
        Row(Modifier.fillMaxWidth().selectableGroup().padding(horizontal = 16.dp, vertical = 10.dp), Arrangement.spacedBy(8.dp)) {
            Chip(if (ru) "Новый" else "New", !Design.material, Modifier.weight(1f)) { Design.choose(context, false) }
            Chip("Material", Design.material, Modifier.weight(1f)) { Design.choose(context, true) }
        }
    }
}
