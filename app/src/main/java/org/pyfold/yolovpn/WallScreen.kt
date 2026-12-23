package org.pyfold.yolovpn

import androidx.compose.foundation.layout.*
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import org.pyfold.yolovpn.design.*
import org.pyfold.yolovpn.tunnel.*
import org.pyfold.yolovpn.design.R as D

private val doors = listOf(
    Triple(Wall.WIFI, D.drawable.ic_wifi, "Wi-Fi"),
    Triple(Wall.MOBILE, D.drawable.ic_signal_cellular_alt, "мобильная сеть"),
    Triple(Wall.VPN, D.drawable.ic_vpn_key, "VPN"),
    Triple(Wall.LAN, D.drawable.ic_home, "домашняя сеть"),
)

@Composable
fun WallScreen(ui: Ui, change: ((Settings) -> Settings) -> Unit, back: () -> Unit) {
    val c = MaterialTheme.colorScheme
    val w = ui.settings.wall
    var query by remember { mutableStateOf("") }
    var system by remember { mutableStateOf(false) }
    fun set(f: (Wall) -> Wall) = change { it.copy(wall = f(it.wall)) }
    fun new(a: AppInfo) = w.strict && a.name !in w.known && a.name !in w.closed
    val shown = remember(ui.apps, query, system, w.on) {
        ui.apps.filter { (system || !it.system || query.isNotEmpty() || it.name in w.closed) && it.title.contains(query.trim(), true) }.sortedByDescending { new(it) }
    }
    Page("Файрвол", back) {
        item {
            Group {
                Toggle("Включить", w.on, "Работает и без VPN, и после перезагрузки. Нужен root", D.drawable.ic_shield) { v -> set { it.copy(on = v) } }
                Toggle("Новым приложениям сеть закрыта", w.strict, "Пока не разрешишь сам", D.drawable.ic_lock) { v ->
                    set { it.copy(strict = v, known = if (v) ui.apps.map { a -> a.name } else emptyList()) }
                }
                Toggle("Только через VPN", w.onlyVpn, "Мимо VPN ходят лишь приложения из комнаты «Прямая». Если VPN выключен, остальные без сети", D.drawable.ic_vpn_key) { v -> set { it.copy(onlyVpn = v) } }
            }
        }
        item {
            Column(Modifier.padding(top = 8.dp), Arrangement.spacedBy(10.dp)) {
                Text("Нажми на значок, чтобы закрыть приложению Wi-Fi, мобильную сеть, VPN или домашнюю сеть", Modifier.padding(horizontal = 10.dp), color = c.onSurfaceVariant)
                Field(query, "Найти приложение", icon = D.drawable.ic_search) { query = it }
            }
        }
        items(shown.size, key = { shown[it].name }) { i ->
            val a = shown[i]
            val bits = w.closed[a.name] ?: 0
            val stopped = ui.stopped[a.uid.toString()] ?: 0
            Tile(Modifier.fillMaxWidth()) {
                Row(horizontalArrangement = Arrangement.spacedBy(14.dp), verticalAlignment = Alignment.CenterVertically) {
                    AppIcon(a.name)
                    Column(Modifier.weight(1f)) {
                        Text(a.title, style = MaterialTheme.typography.titleMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        val text = if (new(a)) "Новое, сеть закрыта" else if (stopped > 0) "Остановлено пакетов: $stopped" else ""
                        if (text.isNotEmpty()) Text(text, color = if (new(a)) c.error else c.onSurfaceVariant, style = MaterialTheme.typography.bodySmall)
                    }
                    if (new(a)) RoundButton(D.drawable.ic_check, "Разрешить: ${a.title}", color = c.primaryContainer) { set { it.copy(known = it.known + a.name) } }
                }
                Spacer(Modifier.height(10.dp))
                Row(Modifier.fillMaxWidth(), Arrangement.SpaceBetween) {
                    for ((bit, icon, name) in doors) {
                        val shut = bits and bit != 0
                        RoundButton(if (shut) D.drawable.ic_block else icon, (if (shut) "Открыть" else "Закрыть") + ": $name, ${a.title}", color = if (shut) c.errorContainer else c.surfaceContainerHighest) {
                            set {
                                val next = (it.closed[a.name] ?: 0) xor bit
                                it.copy(closed = if (next == 0) it.closed - a.name else it.closed + (a.name to next), known = if (it.strict) (it.known + a.name).distinct() else it.known)
                            }
                        }
                    }
                }
            }
        }
        if (!system && query.isEmpty()) item(key = "more") { BigButton("Показать системные", Modifier.fillMaxWidth(), quiet = true) { system = true } }
    }
}
