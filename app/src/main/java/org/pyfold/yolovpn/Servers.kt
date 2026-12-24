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
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.graphics.FilterQuality
import kotlinx.serialization.json.jsonPrimitive

@Composable
fun ServersScreen(ui: Ui, model: Model, outside: Outside) {
    var adding by remember { mutableStateOf(false) }
    var opened by remember { mutableStateOf<String?>(null) }
    ServerList(ui, { adding = true }, { opened = it }, model::refreshSubscriptions)
    if (adding) {
        val clip = LocalClipboardManager.current
        var url by remember { mutableStateOf<String?>(null) }
        Sheet("Добавить сервер", { adding = false }) {
            val u = url
            if (u == null) {
                AddWays(model.door() != null) { way ->
                    when (way) {
                        "url" -> url = ""
                        else -> {
                            adding = false
                            when (way) {
                                "qr" -> outside.scan()
                                "paste" -> clip.getText()?.text?.let(model::import) ?: model.say("Буфер пуст")
                                "file" -> outside.file()
                                "own" -> model.ssh(SshForm())
                                "door" -> model.addDoor()
                            }
                        }
                    }
                }
            } else {
                Text("Адрес увидит только тот, кто раздаёт подписку. Модель телефона и версия приложения не передаются.", color = MaterialTheme.colorScheme.onSurfaceVariant)
                Field(u, "https://", icon = D.drawable.ic_link, keyboard = KeyboardOptions(keyboardType = KeyboardType.Uri)) { url = it }
                BigButton("Загрузить", Modifier.fillMaxWidth(), enabled = u.trim().startsWith("https://")) {
                    model.subscribe(u)
                    adding = false
                }
            }
        }
    }
    ui.settings.servers.firstOrNull { it.id == opened }?.let { s ->
        ServerSheet(ui, s, model, outside) { opened = null }
    }
    ui.guests?.let { g -> Sheet(if (g.link.isEmpty()) "Гости" else "Приглашение", { model.guests(null) }) { GuestBody(g, model::invite, model::dismiss, outside::share, model::closeInvitation) } }
    ui.ssh?.let { f -> Sheet("Свой сервер", { if (!f.busy) model.ssh(null) }) { SshBody(f, model::ssh, model::askFingerprint, model::install) } }
}

@Composable
fun ServerList(ui: Ui, onAdd: () -> Unit, onOpen: (String) -> Unit, onRefresh: () -> Unit) {
    val c = MaterialTheme.colorScheme
    val active = ui.tunnel.core.rooms.values.filter { it.state == "on" }.map { it.server }.toSet()
    val pings = ui.tunnel.core.rooms.values.flatMap { it.pings.entries }.associate { it.key to it.value }
    Page("Серверы", actions = {
        if (ui.settings.subscriptions.isNotEmpty()) RoundButton(D.drawable.ic_refresh, "Обновить подписки", onClick = onRefresh)
        RoundButton(D.drawable.ic_add, "Добавить", color = c.primaryContainer, onClick = onAdd)
    }) {
        if (ui.busy) item(key = "busy") { Text("Загружаю", Modifier.padding(horizontal = 12.dp), color = c.primary, style = MaterialTheme.typography.titleMedium) }
        if (ui.settings.servers.isEmpty()) {
            item(key = "empty") {
                Column(Modifier.fillMaxWidth().padding(vertical = 36.dp), Arrangement.spacedBy(18.dp), Alignment.CenterHorizontally) {
                    FigureBox("cookie", c.primaryContainer, Modifier.size(150.dp)) { Glyph(D.drawable.ic_dns, tint = c.onPrimaryContainer, size = 60.dp) }
                    Text("Здесь будут твои серверы", style = MaterialTheme.typography.headlineSmall)
                    Text("Подойдёт ссылка, QR-код, файл WireGuard или чистый VPS", color = c.onSurfaceVariant, textAlign = TextAlign.Center)
                    BigButton("Добавить", icon = D.drawable.ic_add, onClick = onAdd)
                }
            }
        }
        items(ui.settings.servers.size, key = { ui.settings.servers[it].id }) { i ->
            val s = ui.settings.servers[i]
            val on = s.id in active
            Tile(Modifier.fillMaxWidth().animateItem(), if (on) c.secondaryContainer else c.surfaceContainer, onClick = { onOpen(s.id) }) {
                Row(horizontalArrangement = Arrangement.spacedBy(16.dp), verticalAlignment = Alignment.CenterVertically) {
                    Badge(D.drawable.ic_dns, size = 52.dp, color = if (on) c.primary else c.primaryContainer, ink = if (on) c.onPrimary else c.onPrimaryContainer)
                    Column(Modifier.weight(1f)) {
                        Text(s.name, style = MaterialTheme.typography.titleLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        Text(s.kinds().distinct().joinToString(", ") { kindName(it) }, color = c.onSurfaceVariant)
                    }
                    val ping = s.kinds().mapNotNull { pings[s.id + "/" + it] }.minOrNull()
                    if (ping != null) Text("$ping мс", color = c.primary, style = MaterialTheme.typography.titleMedium)
                }
            }
        }
    }
}

@Composable
fun AddWays(door: Boolean = false, onWay: (String) -> Unit) {
    Group {
        Line("Сканировать QR-код", icon = D.drawable.ic_qr_code_2, onClick = { onWay("qr") })
        Line("Вставить ссылку", text = "yolo, vless, trojan, vmess, ss, vpn", icon = D.drawable.ic_content_paste, onClick = { onWay("paste") })
        Line("Открыть файл", text = "WireGuard или AmneziaWG", icon = D.drawable.ic_folder_open, onClick = { onWay("file") })
        Line("Подписка", text = "Список серверов по адресу", icon = D.drawable.ic_cloud_download, onClick = { onWay("url") })
    }
    Group {
        if (door) Line("Встроенный сервер", text = "Общий, работает сразу", icon = D.drawable.ic_public, onClick = { onWay("door") })
        Line("Свой сервер", text = "Чистый VPS превратится в VPN сам", icon = D.drawable.ic_terminal, onClick = { onWay("own") })
    }
}

@Composable
private fun ServerSheet(ui: Ui, s: Server, model: Model, outside: Outside, onClose: () -> Unit) {
    var name by remember(s.id) { mutableStateOf(s.name) }
    var sharing by remember { mutableStateOf(false) }
    var sure by remember { mutableStateOf(false) }
    val c = MaterialTheme.colorScheme
    fun rename() {
        if (name.isNotBlank() && name != s.name) model.change { x -> x.copy(servers = x.servers.map { if (it.id == s.id) it.copy(name = name.trim()) else it }) }
    }
    Sheet(s.name, {
        rename()
        onClose()
    }) {
        Field(name, "Название", icon = D.drawable.ic_edit) { name = it }
        val pings = ui.tunnel.core.rooms.values.flatMap { it.pings.entries }.associate { it.key to it.value }
        Group {
            for (l in s.links) {
                val k = l["kind"]?.jsonPrimitive?.content.orEmpty()
                val name = if (k == "bridge") "Обход: " + l["name"]?.jsonPrimitive?.content.orEmpty() else kindName(k)
                val text = when {
                    k == "awg" -> "Быстрый путь"
                    k == "bridge" -> "Для сетей с белыми списками"
                    else -> "Похож на обычный сайт"
                }
                Line(name, text = text, icon = if (k == "awg") D.drawable.ic_bolt else if (k == "bridge") D.drawable.ic_route else D.drawable.ic_visibility_off) {
                    pings[s.id + "/" + k]?.let { Text("$it мс", color = c.primary, style = MaterialTheme.typography.titleMedium) }
                }
            }
        }
        if (ui.tunnel.core.rooms.values.any { it.server == s.id && it.owner }) {
            Group {
                Line("Гости", text = "Доступ на срок или с лимитом", icon = D.drawable.ic_key, onClick = {
                    rename()
                    onClose()
                    model.guests(s.id)
                })
            }
        }
        if (sharing) {
            val text = remember(s) { model.link(s) }
            Text("В этом коде ключи. Кто его получит, сможет пользоваться сервером от твоего имени. Одну ссылку на двух телефонах сразу не используй.", color = c.onSurfaceVariant)
            val code = remember(text) { Model.qr(text) }
            if (code != null) {
                Image(code, "QR-код сервера", Modifier.fillMaxWidth().aspectRatio(1f).clip(LocalForm.current.shape(28)), filterQuality = FilterQuality.None)
            }
            BigButton("Отправить ссылкой", Modifier.fillMaxWidth(), D.drawable.ic_share, quiet = true) { outside.share(text) }
        } else {
            BigButton("Поделиться", Modifier.fillMaxWidth(), D.drawable.ic_share, quiet = true) { sharing = true }
        }
        BigButton(if (sure) "Точно удалить? Ключи не вернуть" else "Удалить", Modifier.fillMaxWidth(), D.drawable.ic_delete, quiet = true) {
            if (sure) {
                onClose()
                model.change { x ->
                    x.copy(
                        servers = x.servers.filter { it.id != s.id },
                        rooms = x.rooms.map { r -> r.copy(servers = r.servers - s.id, entry = if (r.entry == s.id) "" else r.entry, exit = if (r.exit == s.id) "" else r.exit) },
                    )
                }
            }
            sure = true
        }
    }
}

@Composable
fun GuestBody(g: Guests, onInvite: (String, Int, Int) -> Unit, onDismiss: (String) -> Unit, onShare: (String) -> Unit, onDone: () -> Unit) {
    val c = MaterialTheme.colorScheme
    if (g.link.isNotEmpty()) {
        Text("Покажи код гостю или отправь ссылку. Сервер её не хранит, второй раз она не появится. Одна ссылка на один телефон.", color = c.onSurfaceVariant)
        val code = remember(g.link) { Model.qr(g.link) }
        if (code != null) Image(code, "QR-код для гостя", Modifier.fillMaxWidth().aspectRatio(1f).clip(LocalForm.current.shape(28)), filterQuality = FilterQuality.None)
        BigButton("Отправить ссылкой", Modifier.fillMaxWidth(), D.drawable.ic_share, quiet = true) { onShare(g.link) }
        BigButton("Готово", Modifier.fillMaxWidth(), D.drawable.ic_check, onClick = onDone)
        return
    }
    var name by remember { mutableStateOf("") }
    var days by remember { mutableIntStateOf(1) }
    var gb by remember { mutableIntStateOf(10) }
    var sure by remember { mutableStateOf("") }
    if (g.error.isNotEmpty()) Text(g.error, color = c.error)
    if (g.guests.isNotEmpty()) {
        Group(title = "Сейчас есть доступ") {
            for (x in g.guests) {
                val time = when {
                    !x.open -> "Доступ закончился"
                    x.until == 0L -> "Без срока"
                    else -> "До " + java.text.SimpleDateFormat("d MMM, HH:mm", java.util.Locale.forLanguageTag("ru")).format(java.util.Date(x.until * 1000))
                }
                val traffic = bytes(x.used) + if (x.limit > 0) " из " + bytes(x.limit) else ""
                Line(x.name, text = if (sure == x.id) "Нажми ещё раз, и доступ закроется" else "$time · $traffic", icon = D.drawable.ic_vpn_key) {
                    RoundButton(D.drawable.ic_close, "Закрыть доступ: ${x.name}", color = if (sure == x.id) c.errorContainer else c.surfaceContainerHighest) {
                        if (sure == x.id) onDismiss(x.id) else sure = x.id
                    }
                }
            }
        }
    }
    Group(title = "Новый гость") {
        Field(name, "Имя", Modifier.padding(horizontal = 14.dp, vertical = 6.dp), icon = D.drawable.ic_edit) { name = it }
        Row(Modifier.horizontalScroll(rememberScrollState()).padding(horizontal = 14.dp, vertical = 6.dp), Arrangement.spacedBy(8.dp)) {
            for ((n, t) in listOf(1 to "День", 7 to "Неделя", 30 to "Месяц", 0 to "Без срока")) Chip(t, days == n) { days = n }
        }
        Row(Modifier.horizontalScroll(rememberScrollState()).padding(horizontal = 14.dp, vertical = 6.dp), Arrangement.spacedBy(8.dp)) {
            for ((n, t) in listOf(1 to "1 ГБ", 10 to "10 ГБ", 50 to "50 ГБ", 0 to "Без лимита")) Chip(t, gb == n) { gb = n }
        }
    }
    BigButton(if (g.busy) "Спрашиваю сервер" else "Пригласить", Modifier.fillMaxWidth(), D.drawable.ic_add, enabled = !g.busy) { onInvite(name.trim(), days, gb) }
}

@Composable
fun SshBody(f: SshForm, onChange: (SshForm) -> Unit, onAsk: () -> Unit, onInstall: () -> Unit) {
    val c = MaterialTheme.colorScheme
    when {
        f.busy && f.fingerprint.isNotEmpty() -> {
            Column(Modifier.fillMaxWidth().padding(vertical = 20.dp), Arrangement.spacedBy(18.dp), Alignment.CenterHorizontally) {
                FigureBox("cookie", c.primaryContainer, Modifier.size(150.dp), turning = true) {}
                Text(f.step.ifEmpty { "Подключаюсь" }, style = MaterialTheme.typography.headlineSmall)
            }
        }
        f.fingerprint.isNotEmpty() -> {
            Text("Сервер показал свой отпечаток. Сверь его с панелью хостинга: так видно, что по дороге никого нет.", color = c.onSurfaceVariant)
            Tile(Modifier.fillMaxWidth(), c.surfaceContainerHigh) { Text(f.fingerprint, style = MaterialTheme.typography.titleSmall) }
            if (f.error.isNotEmpty()) Text(f.error, color = c.error)
            Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                BigButton("Назад", Modifier.weight(1f), quiet = true) { onChange(f.copy(fingerprint = "", error = "")) }
                BigButton("Установить", Modifier.weight(1f), onClick = onInstall)
            }
        }
        else -> {
            var byKey by remember { mutableStateOf(f.key.isNotEmpty()) }
            Text("Нужен VPS с Linux и systemd. Приложение поставит на него AmneziaWG и Reality. Пароль нигде не сохраняется.", color = c.onSurfaceVariant)
            Field(f.address, "Адрес сервера", icon = D.drawable.ic_dns, keyboard = KeyboardOptions(keyboardType = KeyboardType.Uri)) { onChange(f.copy(address = it)) }
            Field(f.user, "Пользователь", icon = D.drawable.ic_terminal) { onChange(f.copy(user = it)) }
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Chip("Пароль", !byKey, Modifier.weight(1f)) {
                    byKey = false
                    onChange(f.copy(key = ""))
                }
                Chip("Ключ SSH", byKey, Modifier.weight(1f)) { byKey = true }
            }
            if (byKey) Field(f.key, "Вставь закрытый ключ", lines = 4, icon = D.drawable.ic_key) { onChange(f.copy(key = it)) }
            Field(
                f.password, if (byKey) "Пароль ключа, если есть" else "Пароль", icon = D.drawable.ic_lock,
                keyboard = KeyboardOptions(keyboardType = KeyboardType.Password), look = PasswordVisualTransformation(),
            ) { onChange(f.copy(password = it)) }
            if (f.error.isNotEmpty()) Text(f.error, color = c.error)
            BigButton(if (f.busy) "Подключаюсь" else "Дальше", Modifier.fillMaxWidth(), enabled = !f.busy && f.address.isNotBlank() && (f.password.isNotEmpty() || f.key.isNotBlank()), onClick = onAsk)
        }
    }
}
