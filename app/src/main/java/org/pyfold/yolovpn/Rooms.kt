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
import android.app.Application
import androidx.compose.foundation.gestures.detectDragGesturesAfterLongPress
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.boundsInRoot
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.semantics.CustomAccessibilityAction
import androidx.compose.ui.semantics.customActions
import androidx.compose.ui.semantics.semantics
import kotlin.math.roundToInt

@Composable
fun AppIcon(name: String, modifier: Modifier = Modifier, size: Dp = 44.dp) {
    val app = LocalContext.current.applicationContext
    val image by produceState(Model.cachedIcon(name), name) { if (value == null && app is Application) value = Model.icon(app, name) }
    val shape = LocalForm.current.shape((size.value * 0.32f).toInt())
    val i = image
    if (i != null) {
        Image(i, null, modifier.size(size).clip(shape))
    } else {
        Box(modifier.size(size).slab(shape, MaterialTheme.colorScheme.surfaceContainerHighest))
    }
}

@Composable
fun AppStack(names: List<String>, size: Dp = 30.dp) {
    Row(horizontalArrangement = Arrangement.spacedBy((-8).dp)) { for (n in names) AppIcon(n, size = size) }
}

/** An app under the finger. */
private data class Drag(val app: AppInfo, val at: Offset, val over: String? = null)

@Composable
fun RoomsScreen(ui: Ui, onMove: (String, String?) -> Unit, onRoom: (Room) -> Unit) {
    var drag by remember { mutableStateOf<Drag?>(null) }
    var picked by remember { mutableStateOf<AppInfo?>(null) }
    var room by remember { mutableStateOf<String?>(null) }
    var query by remember { mutableStateOf("") }
    var system by remember { mutableStateOf(false) }
    val doors = remember { HashMap<String, Rect>() }
    val touch = LocalHapticFeedback.current
    val s = ui.settings
    val names = remember(ui.apps) { ui.apps.associateBy { it.name } }
    val shown = remember(ui.apps, query, system) { ui.apps.filter { (system || !it.system || query.isNotEmpty()) && it.title.contains(query.trim(), true) } }

    Box(Modifier.fillMaxSize()) {
        Page("Комнаты") {
            for (r in s.rooms) {
                item(key = "room-" + r.id) {
                    RoomCard(ui, r, s.apps.filterValues { it == r.id }.keys.mapNotNull { names[it] }.sortedBy { it.title }) { room = r.id }
                }
            }
            item(key = "search") {
                Column(Modifier.padding(top = 8.dp), Arrangement.spacedBy(10.dp)) {
                    Text("Удержи приложение и перетащи в комнату", Modifier.padding(horizontal = 10.dp), color = MaterialTheme.colorScheme.onSurfaceVariant)
                    Field(query, "Найти приложение", icon = D.drawable.ic_search) { query = it }
                }
            }
            items(shown.size, key = { shown[it].name }) { i ->
                val a = shown[i]
                var origin by remember { mutableStateOf(Offset.Zero) }
                val now = s.rooms.firstOrNull { it.id == (s.apps[a.name] ?: s.home) }
                Row(
                    Modifier.fillMaxWidth().animateItem()
                        .onGloballyPositioned { origin = it.positionInRoot() }
                        .slab(LocalForm.current.shape(24), MaterialTheme.colorScheme.surfaceContainer)
                        .pointerInput(a.name) {
                            detectDragGesturesAfterLongPress(
                                onDragStart = {
                                    touch.performHapticFeedback(HapticFeedbackType.LongPress)
                                    drag = Drag(a, origin + it)
                                },
                                onDragEnd = {
                                    drag?.let { d -> if (d.over != null) onMove(d.app.name, d.over) }
                                    drag = null
                                },
                                onDragCancel = { drag = null },
                            ) { change, by ->
                                change.consume()
                                drag = drag?.let { d ->
                                    val at = d.at + by
                                    val over = doors.entries.firstOrNull { it.value.contains(at) }?.key
                                    if (over != d.over && over != null) touch.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                    d.copy(at = at, over = over)
                                }
                            }
                        }
                        // the same without dragging, for those who don't see or can't hold
                        .semantics { customActions = s.rooms.map { r -> CustomAccessibilityAction("В комнату ${r.name}") { onMove(a.name, r.id); true } } }
                        .clickable { picked = a }
                        .padding(horizontal = 14.dp, vertical = LocalForm.current.space(10)),
                    Arrangement.spacedBy(14.dp), Alignment.CenterVertically,
                ) {
                    AppIcon(a.name)
                    Text(a.title, Modifier.weight(1f), style = MaterialTheme.typography.titleMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    if (now != null) {
                        val mine = a.name in s.apps
                        Row(
                            Modifier.slab(CircleShape, if (mine) MaterialTheme.colorScheme.primaryContainer else MaterialTheme.colorScheme.surfaceContainerHighest).padding(start = 9.dp, end = 13.dp, top = 6.dp, bottom = 6.dp),
                            Arrangement.spacedBy(5.dp), Alignment.CenterVertically,
                        ) {
                            val ink = if (mine) MaterialTheme.colorScheme.onPrimaryContainer else MaterialTheme.colorScheme.onSurfaceVariant
                            Glyph(roomIcon(now.icon), tint = ink, size = 18.dp)
                            Text(now.name, color = ink, style = MaterialTheme.typography.labelMedium)
                        }
                    }
                }
            }
            if (!system && query.isEmpty()) item(key = "more") { BigButton("Показать системные", Modifier.fillMaxWidth(), quiet = true) { system = true } }
        }

        // while an app is carried, four doors open at the top, wherever the list has been scrolled to
        AnimatedVisibility(drag != null, Modifier.align(Alignment.TopCenter), enter = slideInVertically(Motion.move()) { -it } + fadeIn(), exit = slideOutVertically(Motion.move()) { -it } + fadeOut()) {
            Column(
                Modifier.fillMaxWidth().background(MaterialTheme.colorScheme.background.copy(alpha = 0.94f)).statusBarsPadding().padding(12.dp),
                Arrangement.spacedBy(10.dp),
            ) {
                for (pair in s.rooms.chunked(2)) {
                    Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) { for (r in pair) Door(r, drag?.over == r.id, Modifier.weight(1f).onGloballyPositioned { doors[r.id] = it.boundsInRoot() }) }
                }
            }
        }
        drag?.let { d ->
            val scale = remember { Animatable(0.7f) }
            LaunchedEffect(Unit) { scale.animateTo(1.25f, Motion.press()) }
            AppIcon(
                d.app.name,
                Modifier.offset { IntOffset((d.at.x - 28.dp.toPx()).roundToInt(), (d.at.y - 56.dp.toPx()).roundToInt()) }.graphicsLayer {
                    scaleX = scale.value
                    scaleY = scale.value
                    rotationZ = -4f
                },
                size = 56.dp,
            )
        }
    }

    picked?.let { a ->
        Sheet(a.title, { picked = null }) {
            Group {
                for (r in s.rooms) {
                    Line(r.name, text = roomText(r), icon = roomIcon(r.icon), onClick = {
                        onMove(a.name, r.id)
                        picked = null
                    }) { if ((s.apps[a.name] ?: s.home) == r.id) Glyph(D.drawable.ic_check, tint = MaterialTheme.colorScheme.primary) }
                }
            }
        }
    }
    s.rooms.firstOrNull { it.id == room }?.let { r -> RoomSheet(ui, r, names, onMove, onRoom) { room = null } }
}

fun roomText(r: Room) = when (r.kind) {
    Room.VPN -> "Через самый быстрый сервер"
    Room.CHAIN -> "Через два сервера подряд"
    Room.DIRECT -> "Без VPN, на полной скорости"
    else -> "Интернета нет совсем"
}

@Composable
private fun Door(r: Room, over: Boolean, modifier: Modifier) {
    val c = MaterialTheme.colorScheme
    val back by animateColorAsState(if (over) c.primary else c.surfaceContainerHigh, Motion.fade(), label = "door")
    val ink by animateColorAsState(if (over) c.onPrimary else c.onSurface, Motion.fade(), label = "ink")
    val scale by animateFloatAsState(if (over) 1.05f else 1f, Motion.press(), label = "scale")
    Row(
        modifier.graphicsLayer {
            scaleX = scale
            scaleY = scale
        }.slab(LocalForm.current.shape(if (over) 40 else 26), back).height(92.dp).padding(horizontal = 18.dp),
        Arrangement.spacedBy(12.dp), Alignment.CenterVertically,
    ) {
        Glyph(roomIcon(r.icon), tint = ink, size = 30.dp)
        Text(r.name, color = ink, style = MaterialTheme.typography.titleLarge)
    }
}

@Composable
private fun RoomCard(ui: Ui, r: Room, apps: List<AppInfo>, onClick: () -> Unit) {
    val c = MaterialTheme.colorScheme
    val home = r.id == ui.settings.home
    val live = ui.tunnel.core.rooms[r.id]
    Tile(Modifier.fillMaxWidth(), if (home) c.secondaryContainer else c.surfaceContainer, onClick = onClick) {
                        val c = MaterialTheme.colorScheme
        Row(horizontalArrangement = Arrangement.spacedBy(16.dp), verticalAlignment = Alignment.CenterVertically) {
            Badge(roomIcon(r.icon), size = 52.dp)
            Column(Modifier.weight(1f)) {
                Text(r.name, style = MaterialTheme.typography.titleLarge)
                val route = ui.settings.servers.firstOrNull { it.id == live?.server }?.name
                Text(if (route != null) route + " · " + live?.ping + " мс" else if (r.kind == Room.CHAIN && r.entry.isEmpty()) "Нужны два сервера" else roomText(r), color = c.onSurfaceVariant)
            }
            if (home) Text("для всех", color = c.primary, style = MaterialTheme.typography.labelMedium)
        }
        if (apps.isNotEmpty()) {
            Spacer(Modifier.height(14.dp))
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                for (a in apps.take(6)) AppIcon(a.name)
                if (apps.size > 6) Text("+${apps.size - 6}", color = c.onSurfaceVariant, style = MaterialTheme.typography.titleMedium)
            }
        }
    }
}

@Composable
private fun RoomSheet(ui: Ui, r: Room, names: Map<String, AppInfo>, onMove: (String, String?) -> Unit, onRoom: (Room) -> Unit, onClose: () -> Unit) {
    val s = ui.settings
    Sheet(r.name, onClose) {
        Text(roomText(r), Modifier.padding(horizontal = 4.dp), color = MaterialTheme.colorScheme.onSurfaceVariant)
        when (r.kind) {
            Room.VPN -> if (s.servers.isNotEmpty()) {
                Group(title = "Серверы") {
                    Toggle("Любой, где быстрее", r.servers.isEmpty()) { onRoom(r.copy(servers = if (it) emptyList() else listOf(s.servers.first().id))) }
                    if (r.servers.isNotEmpty()) {
                        for (v in s.servers) {
                            Toggle(v.name, v.id in r.servers) { on ->
                                val next = if (on) r.servers + v.id else r.servers - v.id
                                onRoom(r.copy(servers = next))
                            }
                        }
                    }
                }
            }
            Room.CHAIN -> {
                Text(
                    "Вход знает тебя, но не видит, что ты открываешь. Выход видит адреса сайтов, но не знает тебя. Смысл есть, если серверы у разных владельцев.",
                    Modifier.padding(horizontal = 4.dp), color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                if (s.servers.size < 2) {
                    Tile(Modifier.fillMaxWidth(), MaterialTheme.colorScheme.tertiaryContainer) {
                        Text("Добавь второй сервер. Пока его нет, приложения этой комнаты сидят без сети.", color = MaterialTheme.colorScheme.onTertiaryContainer)
                    }
                } else {
                    Group(title = "Вход") { for (v in s.servers) Pick(v.name, r.entry == v.id) { onRoom(r.copy(entry = v.id, exit = if (r.exit == v.id) r.entry else r.exit)) } }
                    Group(title = "Выход") { for (v in s.servers.filter { it.has("awg") }) Pick(v.name, r.exit == v.id) { onRoom(r.copy(exit = v.id, entry = if (r.entry == v.id) r.exit else r.entry)) } }
                }
            }
        }
        if (r.kind == Room.VPN || r.kind == Room.CHAIN) {
            Group {
                Toggle("Белый шум", r.noise, "Прячет ритм и размер трафика. Около 60 МБ в час, пока комната в деле. Работает со своим сервером", D.drawable.ic_visibility_off) { onRoom(r.copy(noise = it)) }
            }
        }
        val apps = s.apps.filterValues { it == r.id }.keys.mapNotNull { names[it] }.sortedBy { it.title }
        if (apps.isNotEmpty()) {
            Group(title = "Приложения") {
                for (a in apps) Line(a.title, lead = { AppIcon(a.name) }) { RoundButton(D.drawable.ic_close, "Убрать ${a.title}", color = MaterialTheme.colorScheme.surfaceContainerHighest) { onMove(a.name, null) } }
            }
        }
    }
}

@Composable
fun Pick(title: String, on: Boolean, text: String? = null, icon: Int? = null, onClick: () -> Unit) {
    Line(title, text = text, icon = icon, onClick = onClick) { if (on) Glyph(D.drawable.ic_check, tint = MaterialTheme.colorScheme.primary, size = 28.dp) }
}
