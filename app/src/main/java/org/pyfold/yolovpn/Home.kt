package org.pyfold.yolovpn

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

fun roomIcon(name: String) = when (name) {
    "bolt" -> D.drawable.ic_bolt
    "shield" -> D.drawable.ic_shield
    "public" -> D.drawable.ic_public
    else -> D.drawable.ic_block
}

fun kindName(kind: String) = when (kind) {
    "awg" -> "AmneziaWG"
    "xray" -> "Reality"
    "call" -> "Под звонок"
    "bridge" -> "Обход"
    else -> ""
}

@Composable
fun HomeScreen(ui: Ui, onPower: () -> Unit, onSettings: () -> Unit, onTab: (Tab) -> Unit, onCheck: () -> Unit, onVpnSettings: () -> Unit, onPanic: () -> Unit = {}) {
    val c = MaterialTheme.colorScheme
    val t = ui.tunnel
    val on = t.phase == Phase.ON
    val link = t.core.rooms[ui.settings.home]
    val server = ui.settings.servers.firstOrNull { it.id == link?.server }
    var report by remember { mutableStateOf(false) }
    Page("YoloVPN", actions = {
        RoundButton(D.drawable.ic_warning, if (t.panic) "Вернуть сеть" else "Паника: отрезать сеть", color = if (t.panic) c.error else c.surfaceContainerHigh, onClick = onPanic)
        RoundButton(D.drawable.ic_settings, "Настройки", onClick = onSettings)
    }) {
        item(key = "power") {
            Column(Modifier.fillMaxWidth().padding(vertical = LocalForm.current.space(10)), horizontalAlignment = Alignment.CenterHorizontally) {
                val figure = when (t.phase) {
                    Phase.ON -> ui.settings.look.figure
                    Phase.SEARCH -> "cookie"
                    Phase.PAUSED -> "circle"
                    else -> "square"
                }
                val color = when (t.phase) {
                    Phase.ON -> c.primary
                    Phase.SEARCH -> c.primaryContainer
                    Phase.FAIL -> c.errorContainer
                    else -> c.surfaceContainerHighest
                }
                val ink = when (t.phase) {
                    Phase.ON -> c.onPrimary
                    Phase.SEARCH -> c.onPrimaryContainer
                    Phase.FAIL -> c.onErrorContainer
                    else -> c.onSurface
                }
                Box(Modifier.size(264.dp), Alignment.Center) {
                    FigureBox(
                        figure, color, Modifier.fillMaxSize(),
                        halo = color.copy(alpha = 0.22f), turning = t.phase == Phase.SEARCH,
                        label = if (t.phase == Phase.OFF) "Включить VPN" else "Отключить VPN", onClick = onPower,
                    ) {
                        Glyph(if (t.phase == Phase.PAUSED) D.drawable.ic_pause else D.drawable.ic_power_settings_new, tint = ink, size = 92.dp)
                    }
                }
                Spacer(Modifier.height(14.dp))
                AnimatedContent(t.phase, transitionSpec = { (slideInVertically(Motion.move()) { it / 2 } + fadeIn()) togetherWith (slideOutVertically(Motion.move()) { -it / 2 } + fadeOut()) }, label = "phase") {
                    Text(it.title(), style = MaterialTheme.typography.displaySmall)
                }
                Text(
                    when {
                        t.panic -> "Паника: сеть только у выбранных приложений"
                        ui.settings.servers.isEmpty() -> "Добавь сервер, и можно включать"
                        on && server != null -> server.name + " · " + kindName(link?.kind.orEmpty()) + " · " + link?.ping + " мс" + (if (link?.second == true) " · две сети" else "") + (if (t.core.spare) " · запасной DNS" else "") + (if (t.core.whitelist) " · здесь белые списки" else "")
                        t.phase == Phase.PAUSED -> "Для этой сети задана пауза"
                        t.error.isNotEmpty() -> t.error
                        t.phase == Phase.SEARCH -> "Проверяю " + plural(ui.settings.servers.sumOf { it.links.size }, "путь", "пути", "путей")
                        else -> "Нажми, чтобы включить"
                    },
                    Modifier.padding(top = 4.dp, start = 20.dp, end = 20.dp),
                    color = c.onSurfaceVariant, style = MaterialTheme.typography.bodyLarge, textAlign = TextAlign.Center,
                )
            }
        }
        for (tile in ui.settings.look.tiles) {
            item(key = tile) {
                when (tile) {
                    "speed" -> SpeedTile(ui.speed)
                    "rooms" -> RoomTiles(ui) { onTab(Tab.ROOMS) }
                    "check" -> CheckTile(ui) {
                        report = true
                        onCheck()
                    }
                }
            }
        }
    }
    if (report) Sheet("Проверка утечек", { report = false }) { CheckReport(ui, onCheck, onVpnSettings) }
}

@Composable
private fun SpeedTile(s: Speed) {
    val c = MaterialTheme.colorScheme
    val path = remember { Path() }
    Tile(
        Modifier.fillMaxWidth().drawBehindGraph(s.past, c.primary, path),
        color = Color.Transparent,
    ) {
        Row(Modifier.fillMaxWidth(), Arrangement.spacedBy(12.dp)) {
            for ((icon, now, all) in listOf(Triple(D.drawable.ic_arrow_downward, s.down, s.core.down), Triple(D.drawable.ic_arrow_upward, s.up, s.core.up))) {
                Row(Modifier.weight(1f), Arrangement.spacedBy(12.dp), Alignment.CenterVertically) {
                    Badge(icon)
                    Column {
                        Row(verticalAlignment = Alignment.Bottom) {
                            Text(rate(now), style = MaterialTheme.typography.headlineSmall)
                            Text(" Мбит/с", Modifier.padding(bottom = 3.dp), color = c.onSurfaceVariant, style = MaterialTheme.typography.labelMedium)
                        }
                        Text("всего " + bytes(all), color = c.onSurfaceVariant, style = MaterialTheme.typography.bodySmall)
                    }
                }
            }
        }
        Spacer(Modifier.height(34.dp))
    }
}

/** The speed of the last seconds as a hill along the bottom of the card. */
@Composable
private fun Modifier.drawBehindGraph(past: List<Long>, color: Color, path: Path): Modifier {
    val back = MaterialTheme.colorScheme.surfaceContainer
    return clip(LocalForm.current.shape(28)).drawBehind {
        drawRect(back)
        if (past.size < 2) return@drawBehind
        val top = past.max().coerceAtLeast(20_000).toFloat()
        val h = 40.dp.toPx()
        val step = size.width / 47f
        val from = size.width - step * (past.size - 1)
        fun y(i: Int) = size.height - 6.dp.toPx() - past[i] / top * h
        path.rewind()
        path.moveTo(from, y(0))
        for (i in 1 until past.size) {
            val x = from + step * i
            path.cubicTo(x - step / 2, y(i - 1), x - step / 2, y(i), x, y(i))
        }
        drawPath(path, color, style = androidx.compose.ui.graphics.drawscope.Stroke(3.dp.toPx(), cap = StrokeCap.Round))
        path.lineTo(size.width, size.height)
        path.lineTo(from, size.height)
        path.close()
        drawPath(path, Brush.verticalGradient(listOf(color.copy(alpha = 0.3f), Color.Transparent), size.height - h - 10.dp.toPx(), size.height))
    }
}

@Composable
private fun RoomTiles(ui: Ui, onOpen: () -> Unit) {
    val c = MaterialTheme.colorScheme
    val gap = LocalForm.current.space(10)
    Column(verticalArrangement = Arrangement.spacedBy(gap)) {
        for (pair in ui.settings.rooms.chunked(2)) {
            Row(horizontalArrangement = Arrangement.spacedBy(gap)) {
                for (r in pair) {
                    val home = r.id == ui.settings.home
                    Tile(Modifier.weight(1f), if (home) c.secondaryContainer else c.surfaceContainer, onClick = onOpen) {
                        Row(Modifier.fillMaxWidth(), Arrangement.SpaceBetween, Alignment.CenterVertically) {
                            Badge(roomIcon(r.icon))
                            AppStack(ui.settings.apps.filterValues { it == r.id }.keys.take(3).toList())
                        }
                        Spacer(Modifier.height(12.dp))
                        Text(r.name, style = MaterialTheme.typography.titleLarge)
                        Text(roomStatus(ui, r), color = c.onSurfaceVariant, style = MaterialTheme.typography.bodyMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    }
                }
            }
        }
    }
}

fun roomStatus(ui: Ui, r: Room): String {
    val n = ui.settings.apps.count { it.value == r.id }
    val live = ui.tunnel.core.rooms[r.id]
    return when {
        r.id == ui.settings.home -> "остальные приложения"
        r.kind == Room.CHAIN && (r.entry.isEmpty() || r.exit.isEmpty()) -> "нужны два сервера"
        live?.state == "fail" && n > 0 -> live.error
        n == 0 -> "пусто"
        else -> plural(n, "приложение", "приложения", "приложений")
    }
}

data class Finding(val title: String, val text: String, val good: Boolean?, val weight: Int, val fix: Boolean = false)

fun findings(ui: Ui): List<Finding> {
    val t = ui.tunnel
    val c = ui.checkup
    val on = t.phase == Phase.ON
    val asked = c != null && on
    val hidden = asked && c!!.inside.ip.isNotEmpty() && c.inside.ip != c.outside.ip
    return listOf(
        Finding(
            "Адрес скрыт",
            when {
                !on -> "VPN выключен, сайты видят твой адрес"
                hidden -> "Сайты видят " + c!!.inside.ip + (if (c.inside.country.isNotEmpty()) ", " + c.inside.country else "")
                asked -> c!!.inside.error.ifEmpty { "Адрес совпадает с твоим" }
                else -> "Ещё не проверено"
            },
            if (!on) false else if (asked) hidden else null, 40,
        ),
        Finding("DNS внутри туннеля", if (asked && c!!.dns) ui.settings.dns.title + if (c.encrypted) ", зашифрован" else ", без шифрования" else if (on) "Нет ответа" else "VPN выключен", if (asked) c!!.dns else if (on) null else false, 20),
        Finding("IPv6 закрыт", if (on) "Система не пропускает IPv6 мимо туннеля" else "VPN выключен", on, 10),
        Finding("Включается сам", if (t.alwaysOn) "Постоянная VPN включена" else "Включи постоянную VPN в настройках Android", t.alwaysOn, 15, !t.alwaysOn),
        Finding(
            "Без VPN нет сети",
            if (t.lockdown) "Система блокирует всё, пока туннель не поднят" else "Включи блокировку в настройках Android. Прямая комната пойдёт через приложение и продолжит работать",
            t.lockdown, 15, !t.lockdown,
        ),
    )
}

@Composable
private fun CheckTile(ui: Ui, onClick: () -> Unit) {
    val c = MaterialTheme.colorScheme
    val score = findings(ui).sumOf { if (it.good == true) it.weight else 0 }
    Tile(Modifier.fillMaxWidth(), onClick = onClick) {
        Row(horizontalArrangement = Arrangement.spacedBy(16.dp), verticalAlignment = Alignment.CenterVertically) {
            Badge(D.drawable.ic_verified_user, color = c.tertiaryContainer, ink = c.onTertiaryContainer)
            Column(Modifier.weight(1f)) {
                Text("Проверка утечек", style = MaterialTheme.typography.titleMedium)
                Text(if (ui.checking) "Проверяю" else "Адрес, DNS, IPv6 и блокировка", color = c.onSurfaceVariant, style = MaterialTheme.typography.bodyMedium)
            }
            Text("$score", color = c.primary, style = MaterialTheme.typography.headlineLarge)
        }
    }
}

@Composable
fun ColumnScope.CheckReport(ui: Ui, onCheck: () -> Unit, onFix: () -> Unit) {
    val c = MaterialTheme.colorScheme
    val list = findings(ui)
    val score = list.sumOf { if (it.good == true) it.weight else 0 }
    Row(Modifier.padding(horizontal = 4.dp), Arrangement.spacedBy(18.dp), Alignment.CenterVertically) {
        FigureBox(if (score >= 85) "flower" else if (score >= 50) "cookie" else "sun", if (score >= 50) c.primary else c.errorContainer, Modifier.size(104.dp), turning = ui.checking) {
            Text("$score", color = if (score >= 50) c.onPrimary else c.onErrorContainer, style = MaterialTheme.typography.headlineLarge)
        }
        Text(
            when {
                ui.checking -> "Сравниваю, что видят сайты с VPN и без него"
                score >= 85 -> "Утечек нет"
                score >= 60 -> "Туннель держит. Осталось закрыть время, когда он не поднят"
                else -> "Защита работает не полностью"
            },
            style = MaterialTheme.typography.titleMedium,
        )
    }
    Group {
        for (f in list) {
            val (icon, back, ink) = when (f.good) {
                true -> Triple(D.drawable.ic_check, c.primaryContainer, c.onPrimaryContainer)
                false -> Triple(D.drawable.ic_close, c.errorContainer, c.onErrorContainer)
                null -> Triple(D.drawable.ic_refresh, c.surfaceContainerHighest, c.onSurfaceVariant)
            }
            Line(f.title, text = f.text, lead = { Badge(icon, color = back, ink = ink) }, onClick = if (f.fix) onFix else null)
        }
    }
    Text("Для проверки приложение один раз открывает 1.1.1.1 через туннель и напрямую.", Modifier.padding(horizontal = 4.dp), color = c.onSurfaceVariant, style = MaterialTheme.typography.bodySmall)
    Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
        if (list.any { it.fix }) BigButton("Исправить", Modifier.weight(1f), quiet = true, onClick = onFix)
        BigButton(if (ui.checking) "Проверяю" else "Ещё раз", Modifier.weight(1f), enabled = !ui.checking, onClick = onCheck)
    }
}
