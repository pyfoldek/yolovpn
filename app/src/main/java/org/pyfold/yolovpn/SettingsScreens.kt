package org.pyfold.yolovpn

import org.pyfold.yolovpn.design.DesignGroup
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

val seeds = listOf(0xFF6750A4, 0xFF2F6FE4, 0xFF00897B, 0xFF3E8E41, 0xFFB58A00, 0xFFD8572A, 0xFFC2185B, 0xFF777777)

@Composable
fun SettingsScreens(at: String, ui: Ui, change: ((Settings) -> Settings) -> Unit, outside: Outside, back: () -> Unit, open: (String) -> Unit) {
    when (at) {
        "look" -> LookScreen(ui.settings, change, outside, back)
        "privacy" -> PrivacyScreen(ui, change, outside, back)
        "network" -> NetworkScreen(ui, change, back)
        "about" -> AboutScreen(outside, back)
        else -> SettingsScreen(ui, back, open)
    }
}

@Composable
fun SettingsScreen(ui: Ui, back: () -> Unit, open: (String) -> Unit) {
    Page("Настройки", back) {
        item {
            Group {
                Line("Вид", text = "Цвет, форма, плотность, значок", icon = D.drawable.ic_palette, onClick = { open("look") })
                Line("Приватность", text = "DNS, трекеры, блокировка", icon = D.drawable.ic_key, onClick = { open("privacy") })
                Line("Сеть и сценарии", text = "Обход, российские сайты, две сети", icon = D.drawable.ic_route, onClick = { open("network") })
                Line("Файрвол", text = if (ui.settings.wall.on) "Включён" else "Кому какая сеть закрыта, нужен root", icon = D.drawable.ic_shield, onClick = { open("wall") })
            }
        }
        item { Group { Line("О приложении", text = "Версия ${BuildConfigVersion.name}", icon = D.drawable.ic_info, onClick = { open("about") }) } }
    }
}

object BuildConfigVersion {
    const val name = "0.7.0"
}

@Composable
fun LookScreen(s: Settings, change: ((Settings) -> Settings) -> Unit, outside: Outside, back: () -> Unit) {
    val l = s.look
    val c = MaterialTheme.colorScheme
    fun set(f: (Look) -> Look) = change { it.copy(look = f(it.look)) }
    Page("Вид", back) {
        item { DesignGroup() }
        item {
            Group(title = "Цвет") {
                Row(Modifier.horizontalScroll(rememberScrollState()).padding(horizontal = 16.dp, vertical = 10.dp), Arrangement.spacedBy(12.dp)) {
                    for (seed in seeds) {
                        val on = !l.wallpaper && l.seed == seed.toInt()
                        val shown = scheme(Color(seed), true, false).primary
                        FigureBox(if (on) l.figure else "circle", shown, Modifier.size(58.dp), label = "Цвет", onClick = { set { it.copy(seed = seed.toInt(), wallpaper = false) } }) {
                            if (on) Glyph(D.drawable.ic_check, tint = Color.Black)
                        }
                    }
                }
                Toggle("Цвет обоев", l.wallpaper, icon = D.drawable.ic_wallpaper) { v -> set { it.copy(wallpaper = v) } }
                Toggle("Чёрный фон", l.amoled, "В тёмной теме, бережёт AMOLED", D.drawable.ic_contrast) { v -> set { it.copy(amoled = v) } }
            }
        }
        item {
            Group(title = "Тема") {
                Row(Modifier.padding(horizontal = 14.dp, vertical = 8.dp), Arrangement.spacedBy(8.dp)) {
                    for ((k, t) in listOf("system" to "Как в системе", "dark" to "Тёмная", "light" to "Светлая")) Chip(t, l.theme == k) { set { it.copy(theme = k) } }
                }
            }
        }
        item {
            Group(title = "Форма") {
                Scale("Скругление", D.drawable.ic_rounded_corner, l.corners, 0.4f..1.5f) { v -> set { it.copy(corners = v) } }
                Scale("Простор", D.drawable.ic_density_medium, l.density, 0.7f..1.4f) { v -> set { it.copy(density = v) } }
            }
        }
        item {
            Group(title = "Кнопка на главной") {
                Row(Modifier.horizontalScroll(rememberScrollState()).padding(horizontal = 16.dp, vertical = 10.dp), Arrangement.spacedBy(14.dp)) {
                    for ((k, t) in Figures.names) {
                        FigureBox(k, if (l.figure == k) c.primary else c.surfaceContainerHighest, Modifier.size(72.dp), label = t, onClick = { set { it.copy(figure = k) } }) {
                            Glyph(D.drawable.ic_power_settings_new, tint = if (l.figure == k) c.onPrimary else c.onSurfaceVariant, size = 26.dp)
                        }
                    }
                }
            }
        }
        item {
            val names = mapOf("speed" to "Скорость", "rooms" to "Комнаты", "check" to "Проверка утечек")
            Group(title = "Главный экран") {
                for (k in l.tiles + (names.keys - l.tiles.toSet())) {
                    val on = k in l.tiles
                    Line(names[k].orEmpty(), Modifier, if (on) null else "Скрыто", D.drawable.ic_category, onClick = { set { it.copy(tiles = if (on) it.tiles - k else it.tiles + k) } }) {
                        if (on && l.tiles.first() != k) {
                            RoundButton(D.drawable.ic_arrow_upward, "Выше", color = c.surfaceContainerHighest) {
                                set {
                                    val t = it.tiles.toMutableList()
                                    val i = t.indexOf(k)
                                    t.removeAt(i)
                                    t.add(i - 1, k)
                                    it.copy(tiles = t)
                                }
                            }
                        }
                        Glyph(if (on) D.drawable.ic_check else D.drawable.ic_add, tint = c.primary)
                    }
                }
            }
        }
        item {
            Group(title = "Значок") {
                Row(Modifier.padding(horizontal = 16.dp, vertical = 10.dp), Arrangement.spacedBy(14.dp)) {
                    for ((k, color) in Outside.icons) FigureBox("square", Color(color), Modifier.size(66.dp), label = "Значок", onClick = { outside.icon(k) }) { Glyph(D.drawable.ic_bolt, tint = Color(0xFFEADDFF), size = 32.dp) }
                }
            }
        }
    }
}

@Composable
private fun Scale(title: String, icon: Int, value: Float, range: ClosedFloatingPointRange<Float>, onChange: (Float) -> Unit) {
    var now by remember(value) { mutableFloatStateOf(value) }
    Column {
        Line(title, icon = icon) { Text("${(now * 100).toInt()}%", color = MaterialTheme.colorScheme.primary, style = MaterialTheme.typography.titleMedium) }
        Slider(now, { now = it }, Modifier.padding(horizontal = 20.dp), valueRange = range, onValueChangeFinished = { onChange(now) })
    }
}

@Composable
fun PrivacyScreen(ui: Ui, change: ((Settings) -> Settings) -> Unit, outside: Outside, back: () -> Unit) {
    val s = ui.settings
    var domain by remember { mutableStateOf("") }
    Page("Приватность", back) {
        item {
            Group {
                Toggle("Останавливать трекеры", s.trackers, "Известные сети слежки и рекламы", D.drawable.ic_shield) { v -> change { it.copy(trackers = v) } }
                Toggle("Ловушки", s.traps, "Трекеру отвечает пустышка, а не ошибка. Если приложение стало тормозить на запуске, выключи", D.drawable.ic_radiology) { v -> change { it.copy(traps = v) } }
                Toggle("Скрывать экран", s.secureScreen, "Без снимков и превью в недавних", D.drawable.ic_visibility_off) { v -> change { it.copy(secureScreen = v) } }
                Toggle("Прятать имя сервера", s.hideNotification, "В уведомлении будет только состояние", D.drawable.ic_lock) { v -> change { it.copy(hideNotification = v) } }
                Line("Блокировать сеть без VPN", text = "Открыть настройки Android", icon = D.drawable.ic_gpp_maybe, onClick = outside::vpnSettings)
            }
        }
        item {
            Group(title = "DNS, всегда зашифрован") {
                for (d in Dns.all) Pick(d.title, s.dns.address == d.address, d.address) { change { it.copy(dns = d) } }
                Toggle("Запасной DNS", s.spareDns, Dns.spare(s.dns).title + " через туннель, если основной молчит", D.drawable.ic_refresh) { v -> change { it.copy(spareDns = v) } }
            }
        }
        item { PanicGroup(ui, change) }
        item {
            Group(title = "Свои запреты") {
                Row(Modifier.padding(horizontal = 14.dp, vertical = 6.dp), Arrangement.spacedBy(10.dp), Alignment.CenterVertically) {
                    Field(domain, "example.com", Modifier.weight(1f)) { domain = it }
                    RoundButton(D.drawable.ic_add, "Добавить", color = MaterialTheme.colorScheme.primaryContainer) {
                        val d = domain.trim().lowercase().removePrefix("https://").removePrefix("http://").substringBefore('/')
                        if ('.' in d) {
                            change { it.copy(block = (it.block + d).distinct(), allow = it.allow - d) }
                            domain = ""
                        }
                    }
                }
                for (d in s.block) Line(d) { RoundButton(D.drawable.ic_close, "Убрать $d", color = MaterialTheme.colorScheme.surfaceContainerHighest) { change { it.copy(block = it.block - d) } } }
            }
        }
        if (s.allow.isNotEmpty()) {
            item {
                Group(title = "Разрешено всегда") {
                    for (d in s.allow) Line(d) { RoundButton(D.drawable.ic_close, "Убрать $d", color = MaterialTheme.colorScheme.surfaceContainerHighest) { change { it.copy(allow = it.allow - d) } } }
                }
            }
        }
    }
}

@Composable
private fun PanicGroup(ui: Ui, change: ((Settings) -> Settings) -> Unit) {
    val s = ui.settings
    var picking by remember { mutableStateOf(false) }
    Group(title = "Паника") {
        Toggle("Встряхнуть телефон", s.shake, "Три резких встряхивания при включённом VPN и экране. Повторно вернёт сеть", D.drawable.ic_warning) { v -> change { it.copy(shake = v) } }
        for (p in s.panicAllow) {
            val title = ui.apps.firstOrNull { it.name == p }?.title ?: p
            Line(title, text = "Остаётся с сетью", lead = { AppIcon(p) }) {
                RoundButton(D.drawable.ic_close, "Убрать $title", color = MaterialTheme.colorScheme.surfaceContainerHighest) { change { it.copy(panicAllow = it.panicAllow - p) } }
            }
        }
        Line("Кому оставить сеть", text = if (s.panicAllow.isEmpty()) "Сейчас никому" else "Добавить приложение", icon = D.drawable.ic_add, onClick = { picking = true })
    }
    if (picking) Sheet("Оставить сеть", { picking = false }) {
        var query by remember { mutableStateOf("") }
        Field(query, "Найти приложение", icon = D.drawable.ic_search) { query = it }
        Group {
            for (a in ui.apps.filter { it.name !in s.panicAllow && it.title.contains(query.trim(), ignoreCase = true) }.take(30)) {
                Line(a.title, lead = { AppIcon(a.name) }, onClick = {
                    change { it.copy(panicAllow = it.panicAllow + a.name) }
                    picking = false
                })
            }
        }
    }
}

@Composable
fun NetworkScreen(ui: Ui, change: ((Settings) -> Settings) -> Unit, back: () -> Unit) {
    val s = ui.settings
    val here = ui.tunnel.networkPrint
    var name by remember { mutableStateOf("") }
    Page("Сеть и сценарии", back) {
        item {
            Group(title = "Как подключаться") {
                Pick("Обход через Gcore", s.prefer == "cdn", "Для белых списков. Если не ответит, приложение возьмёт другой путь. На всех 1 ТБ в месяц", D.drawable.ic_route) { change { it.copy(prefer = "cdn") } }
                Pick("Только быстрый", s.prefer == "fast", "Обход выключен. В сетях с белыми списками не подключится", D.drawable.ic_bolt) { change { it.copy(prefer = "fast") } }
            }
        }
        item {
            val can = remember(s.servers) { s.servers.flatMapTo(HashSet()) { it.ways() } }
            Group(title = "Или один протокол, без запасных") {
                val mine = s.servers.any { it.token.isNotEmpty() || "call" in it.ways() }
                for (w in Way.all - "cdn") {
                    if (w in can || s.prefer == w) Pick(Way.name(w), s.prefer == w, wayText(w), wayIcon(w)) { change { it.copy(prefer = w) } }
                    else Line(Way.name(w), text = if (mine) "Появится после первого подключения" else "Твой сервер его не поддерживает", icon = wayIcon(w))
                }
            }
        }
        item {
            Group {
                Toggle("Российское без VPN", s.russian, "Госуслуги, банки, российские сайты и приложения видят твой настоящий адрес. Приложение можно вернуть в VPN в «Комнатах»", D.drawable.ic_home) { v -> change { it.copy(russian = v) } }
                Toggle("Раздавать VPN", s.share, ui.tunnel.shared.ifEmpty { "Устройства точки доступа тоже пойдут через VPN. Нужен root" }, D.drawable.ic_wifi) { v -> change { it.copy(share = v) } }
            }
        }
        item {
            Group(title = "Две сети сразу") {
                Pick("Выключено", s.twin == "off", "Только та сеть, которую выбрал телефон", D.drawable.ic_wifi) { change { it.copy(twin = "off") } }
                Pick("Подстраховка", s.twin == "guard", "Мобильная сеть помогает, когда Wi-Fi подводит. Звонки идут по обеим", D.drawable.ic_shield) { change { it.copy(twin = "guard") } }
                Pick("Складывать", s.twin == "sum", "Большие загрузки идут по обеим сетям и тратят мобильный трафик", D.drawable.ic_speed) { change { it.copy(twin = "sum") } }
            }
        }
        item {
            Group(title = "Пауза") {
                Toggle("В мобильной сети", s.pauseOnMobile, "VPN работает только в Wi-Fi", D.drawable.ic_signal_cellular_alt) { v -> change { it.copy(pauseOnMobile = v) } }
                for (t in s.trusted) Line(t.name, text = if (t.print == here) "Ты сейчас в ней" else "Доверенный Wi-Fi", icon = D.drawable.ic_wifi) {
                    RoundButton(D.drawable.ic_close, "Убрать ${t.name}", color = MaterialTheme.colorScheme.surfaceContainerHighest) { change { it.copy(trusted = it.trusted - t) } }
                }
            }
        }
        item {
            Tile(Modifier.fillMaxWidth()) {
                Text("Доверять этому Wi-Fi", style = MaterialTheme.typography.titleLarge)
                Text(
                    "Сеть узнаётся по роутеру, без доступа к геолокации. В похожей сети с такими же настройками роутера VPN тоже встанет на паузу, поэтому добавляй только домашнюю.",
                    Modifier.padding(top = 4.dp, bottom = 14.dp), color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                when {
                    here.isEmpty() -> Text("Включи VPN, находясь в этом Wi-Fi", color = MaterialTheme.colorScheme.primary, style = MaterialTheme.typography.titleSmall)
                    s.trusted.any { it.print == here } -> Text("Эта сеть уже в списке", color = MaterialTheme.colorScheme.primary, style = MaterialTheme.typography.titleSmall)
                    else -> {
                        Field(name, "Название, например Дом", icon = D.drawable.ic_home) { name = it }
                        Spacer(Modifier.height(10.dp))
                        BigButton("Доверять", Modifier.fillMaxWidth(), enabled = name.isNotBlank()) {
                            change { it.copy(trusted = it.trusted + Trusted(name.trim(), here)) }
                            name = ""
                        }
                    }
                }
            }
        }
    }
}

@Composable
fun AboutScreen(outside: Outside, back: () -> Unit) {
    val c = MaterialTheme.colorScheme
    Page("О приложении", back) {
        item {
            Column(Modifier.fillMaxWidth().padding(vertical = 20.dp), Arrangement.spacedBy(12.dp), Alignment.CenterHorizontally) {
                FigureBox("flower", c.primary, Modifier.size(140.dp)) { Glyph(D.drawable.ic_bolt, tint = c.onPrimary, size = 64.dp) }
                Text("YoloVPN " + BuildConfigVersion.name, style = MaterialTheme.typography.headlineSmall)
                Text("Без аккаунта, аналитики и отчётов", color = c.onSurfaceVariant)
            }
        }
        item {
            Group(title = "Внутри") {
                Line("AmneziaWG", text = "amneziawg-go, лицензия MIT", icon = D.drawable.ic_bolt, onClick = { outside.web("https://github.com/amnezia-vpn/amneziawg-go") })
                Line("Xray", text = "Xray-core, лицензия MPL 2.0", icon = D.drawable.ic_visibility_off, onClick = { outside.web("https://github.com/XTLS/Xray-core") })
                Line("Material Symbols", text = "Google, лицензия Apache 2.0", icon = D.drawable.ic_star, onClick = { outside.web("https://github.com/google/material-design-icons") })
            }
        }
        item {
            Text(
                "VPN не делает тебя анонимным: владелец сервера видит, к каким адресам ты подключаешься. Содержимое сайтов с HTTPS он не видит.",
                Modifier.padding(horizontal = 12.dp), color = c.onSurfaceVariant,
            )
        }
    }
}

fun wayText(way: String) = when (way) {
    "awg" -> "Быстрый, меняет вид пакетов"
    "wg" -> "Обычный, без маскировки. Его легко узнать и заблокировать"
    "hy2" -> "Быстрый даже в плохой сети, похож на шум"
    "xray" -> "Стелс: выглядит как обычный сайт"
    "ss" -> "Стелс: похож на шум"
    "call" -> "Пакеты начинаются как у видеозвонка"
    "cdn" -> "Для белых списков, через сеть Gcore"
    "sni" -> "Притворяется сайтом из белого списка. Помогает не везде"
    else -> "Для сетей с белыми списками"
}

fun wayIcon(way: String) = when {
    way == "awg" || way == "wg" -> D.drawable.ic_bolt
    way == "hy2" -> D.drawable.ic_speed
    way == "call" -> D.drawable.ic_signal_cellular_alt
    Way.bypass(way) -> D.drawable.ic_route
    else -> D.drawable.ic_visibility_off
}
