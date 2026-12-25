package org.pyfold.yolovpn

import org.pyfold.yolovpn.design.slab
import androidx.compose.animation.*
import androidx.compose.animation.core.*
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Slider
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.*
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.*
import org.pyfold.yolovpn.design.*
import org.pyfold.yolovpn.tunnel.*
import org.pyfold.yolovpn.design.R as D

@Composable
fun XrayScreen(ui: Ui, onClear: () -> Unit, onBlock: (String, Boolean) -> Unit) {
    var only by remember { mutableStateOf("all") }
    var open by remember { mutableStateOf<Int?>(null) }
    val apps = remember(ui.apps) { ui.apps.groupBy { it.uid } }
    val groups = remember(ui.flows, only) {
        ui.flows.filter { only == "all" || it.blocked == (only == "blocked") }.groupBy { it.uid }.toList().sortedByDescending { (_, l) -> l.maxOf { it.last } }
    }
    val c = MaterialTheme.colorScheme
    Page("Рентген", actions = { if (ui.flows.isNotEmpty()) RoundButton(D.drawable.ic_delete, "Очистить", onClick = onClear) }) {
        item(key = "sum") {
            val blocked = ui.flows.filter { it.blocked }.sumOf { it.count }
            Tile(Modifier.fillMaxWidth(), c.primaryContainer) {
                Row(horizontalArrangement = Arrangement.spacedBy(18.dp), verticalAlignment = Alignment.CenterVertically) {
                    Glyph(D.drawable.ic_radiology, tint = c.onPrimaryContainer, size = 44.dp)
                    Column {
                        Text(plural(blocked, "попытка остановлена", "попытки остановлены", "попыток остановлено"), color = c.onPrimaryContainer, style = MaterialTheme.typography.titleLarge)
                        Text("Журнал только в памяти. Выключишь VPN, и он исчезнет", color = c.onPrimaryContainer, style = MaterialTheme.typography.bodyMedium)
                    }
                }
            }
        }
        item(key = "filter") {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                for ((k, t) in listOf("all" to "Всё", "open" to "Прошло", "blocked" to "Стоп")) Chip(t, only == k, Modifier.weight(1f)) { only = k }
            }
        }
        if (groups.isEmpty()) {
            item(key = "none") {
                Text(
                    if (ui.tunnel.phase == Phase.ON) "Пока тихо. Открой любое приложение" else "Включи VPN, и здесь будет видно, кто с кем говорит",
                    Modifier.fillMaxWidth().padding(28.dp), color = c.onSurfaceVariant, style = MaterialTheme.typography.bodyLarge, textAlign = TextAlign.Center,
                )
            }
        }
        items(groups.size, key = { groups[it].first }) { i ->
            val (uid, flows) = groups[i]
            val app = apps[uid]?.firstOrNull()
            val opened = open == uid
            Column(Modifier.fillMaxWidth().animateItem().slab(LocalForm.current.shape(28), c.surfaceContainer).animateContentSize(Motion.move())) {
                Line(
                    app?.title ?: if (uid < 0) "Неизвестно" else "Система",
                    text = plural(flows.size, "адрес", "адреса", "адресов") + " · " + bytes(flows.sumOf { it.up + it.down }),
                    lead = { if (app != null) AppIcon(app.name) else Badge(D.drawable.ic_settings, color = c.surfaceContainerHighest, ink = c.onSurfaceVariant) },
                    onClick = { open = if (opened) null else uid },
                ) {
                    val stopped = flows.count { it.blocked }
                    if (stopped > 0) Text("$stopped", Modifier.slab(CircleShape, c.errorContainer).padding(horizontal = 12.dp, vertical = 5.dp), color = c.onErrorContainer, style = MaterialTheme.typography.labelLarge)
                }
                if (opened) for (f in flows.sortedByDescending { it.last }.take(40)) FlowLine(f, onBlock)
            }
        }
    }
}

@Composable
private fun FlowLine(f: Flow, onBlock: (String, Boolean) -> Unit) {
    val c = MaterialTheme.colorScheme
    val name = f.host.any { it.isLetter() } && ':' !in f.host
    Row(Modifier.fillMaxWidth().padding(start = 20.dp, end = 12.dp, top = 6.dp, bottom = 6.dp), Arrangement.spacedBy(10.dp), Alignment.CenterVertically) {
        Column(Modifier.weight(1f)) {
            Text(f.host, color = if (f.blocked) c.error else c.onSurface, style = MaterialTheme.typography.titleSmall, maxLines = 2, overflow = TextOverflow.Ellipsis)
            Text(if (f.blocked) "остановлено · ${f.count}" else "↓ ${bytes(f.down)}  ↑ ${bytes(f.up)}", color = c.onSurfaceVariant, style = MaterialTheme.typography.bodySmall)
        }
        if (name) {
            RoundButton(if (f.blocked) D.drawable.ic_check else D.drawable.ic_block, if (f.blocked) "Разрешить ${f.host}" else "Блокировать ${f.host}", color = c.surfaceContainerHighest) { onBlock(f.host, !f.blocked) }
        }
    }
}
