package org.pyfold.yolovpn

import org.pyfold.yolovpn.design.Wall
import org.pyfold.yolovpn.design.slab
import org.pyfold.yolovpn.design.DockPaint
import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.scaleOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.LocalContentColor
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay
import org.pyfold.yolovpn.design.BigButton
import org.pyfold.yolovpn.design.Glyph
import org.pyfold.yolovpn.design.LocalForm
import org.pyfold.yolovpn.design.Motion
import org.pyfold.yolovpn.design.RoundButton
import org.pyfold.yolovpn.design.springy
import org.pyfold.yolovpn.design.R as D

enum class Tab(val title: String, val icon: Int) {
    HOME("Главная", D.drawable.ic_home),
    ROOMS("Комнаты", D.drawable.ic_meeting_room),
    XRAY("Рентген", D.drawable.ic_radiology),
    SERVERS("Серверы", D.drawable.ic_dns),
}

/** All of the app: four tabs, the settings over them, and the sheets. */
@Composable
fun Screens(ui: Ui, model: Model, pending: String?, imported: () -> Unit, outside: Outside) {
    var tab by rememberSaveable { mutableStateOf(Tab.HOME) }
    var page by rememberSaveable { mutableStateOf<String?>(null) }
    LaunchedEffect(tab, page) { if (tab == Tab.HOME && page == null) model.watchSpeed() }
    LaunchedEffect(tab, page) { if (tab == Tab.XRAY && page == null) model.watchFlows() }
    // the words stay while the message leaves
    var said by remember { mutableStateOf("") }
    LaunchedEffect(ui.message) {
        if (ui.message.isNotEmpty()) said = ui.message
        if (ui.message.isNotEmpty()) {
            delay(3500)
            model.say("")
        }
    }
    BackHandler(page != null || tab != Tab.HOME) { if (page != null) page = if (page == "settings") null else "settings" else tab = Tab.HOME }
    Frame {
        AnimatedContent(
            page ?: tab.name,
            transitionSpec = { (fadeIn(Motion.fade()) + scaleIn(Motion.move(), 0.96f)) togetherWith fadeOut(Motion.fade()) },
            label = "screen",
        ) { at ->
            when (at) {
                "HOME" -> HomeScreen(ui, outside::power, { page = "settings" }, { tab = it }, model::check, outside::vpnSettings, outside::panic)
                "ROOMS" -> RoomsScreen(ui, model::move) { r -> model.change { s -> s.copy(rooms = s.rooms.map { if (it.id == r.id) r else it }) } }
                "XRAY" -> XrayScreen(ui, model::clearFlows) { host, block ->
                    model.change { s ->
                        if (block) s.copy(block = (s.block + host).distinct(), allow = s.allow - host) else s.copy(block = s.block - host, allow = (s.allow + host).distinct())
                    }
                }
                "SERVERS" -> ServersScreen(ui, model, outside)
                "wall" -> {
                    LaunchedEffect(ui.settings.wall.on) { if (ui.settings.wall.on) model.watchStopped() }
                    WallScreen(ui, model::change) { page = "settings" }
                }
                else -> SettingsScreens(at, ui, model::change, outside, { page = if (at == "settings") null else "settings" }, { page = it })
            }
        }
        AnimatedVisibility(page == null, Modifier.align(Alignment.BottomCenter), enter = slideInVertically(Motion.move()) { it }, exit = slideOutVertically(Motion.move()) { it }) {
            Dock(tab) { tab = it }
        }
        AnimatedVisibility(
            ui.message.isNotEmpty(),
            Modifier.align(Alignment.TopCenter).statusBarsPadding().padding(12.dp),
            enter = slideInVertically(Motion.move()) { -it * 2 } + fadeIn(),
            exit = scaleOut(Motion.move(), 0.9f) + fadeOut(),
        ) {
            Box(Modifier.slab(LocalForm.current.shape(24), MaterialTheme.colorScheme.inverseSurface).padding(horizontal = 22.dp, vertical = 16.dp)) {
                Text(said, color = MaterialTheme.colorScheme.inverseOnSurface, style = MaterialTheme.typography.titleSmall)
            }
        }
        if (pending != null) {
            Sheet("Добавить сервер?", imported) {
                Text(
                    "Ссылка пришла из другого приложения. Владелец сервера увидит, какие адреса ты открываешь, поэтому добавляй только те, которым доверяешь.",
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                Text(pending.substringBefore("://") + "://…" + pending.takeLast(12), style = MaterialTheme.typography.titleSmall)
                Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    BigButton("Отмена", Modifier.weight(1f), quiet = true, onClick = imported)
                    BigButton("Добавить", Modifier.weight(1f)) {
                        model.import(pending)
                        imported()
                    }
                }
            }
        }
    }
}

@Composable
fun Frame(content: @Composable androidx.compose.foundation.layout.BoxScope.() -> Unit) {
    CompositionLocalProvider(LocalContentColor provides MaterialTheme.colorScheme.onBackground) {
        Box(Modifier.fillMaxSize().background(MaterialTheme.colorScheme.background), content = content)
    }
}

/** The floating bar: the tab in use opens up to show its name. */
@Composable
fun Dock(tab: Tab, onTab: (Tab) -> Unit) {
    val c = MaterialTheme.colorScheme
    Row(
        Modifier.navigationBarsPadding().padding(bottom = 12.dp).slab(CircleShape, DockPaint.back).padding(7.dp),
        Arrangement.spacedBy(4.dp),
        Alignment.CenterVertically,
    ) {
        for (t in Tab.entries) {
            val on = t == tab
            val source = remember { MutableInteractionSource() }
            val back by animateColorAsState(if (on) DockPaint.chosen else DockPaint.rest, Motion.fade(), label = "back")
            val ink by animateColorAsState(DockPaint.ink(on), Motion.fade(), label = "ink")
            Row(
                Modifier.springy(source, 0.92f).slab(CircleShape, back)
                    .clickable(source, null, role = Role.Tab, onClickLabel = t.title) { onTab(t) }
                    .height(56.dp).padding(horizontal = 18.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Glyph(t.icon, tint = ink, size = 26.dp)
                AnimatedVisibility(on, enter = androidx.compose.animation.expandHorizontally(Motion.move()) + fadeIn(), exit = androidx.compose.animation.shrinkHorizontally(Motion.move()) + fadeOut()) {
                    Text(t.title, Modifier.padding(start = 9.dp), color = ink, style = MaterialTheme.typography.labelLarge, maxLines = 1)
                }
            }
        }
    }
}

/** A list under a large title. */
@Composable
fun Page(title: String, back: (() -> Unit)? = null, actions: @Composable () -> Unit = {}, content: LazyListScope.() -> Unit) = Wall(title) {
    val bars = WindowInsets.safeDrawing.asPaddingValues()
    val form = LocalForm.current
    LazyColumn(
        Modifier.fillMaxSize().imePadding(),
        contentPadding = PaddingValues(12.dp, bars.calculateTopPadding() + 8.dp, 12.dp, bars.calculateBottomPadding() + 104.dp),
        verticalArrangement = Arrangement.spacedBy(form.space(12)),
    ) {
        item(key = "title") {
            Row(Modifier.fillMaxWidth().padding(bottom = 4.dp), Arrangement.spacedBy(12.dp), Alignment.CenterVertically) {
                if (back != null) RoundButton(D.drawable.ic_arrow_back, "Назад", onClick = back)
                Text(title, Modifier.weight(1f).padding(start = if (back == null) 10.dp else 0.dp).semantics { heading() }, style = MaterialTheme.typography.headlineLarge)
                actions()
            }
        }
        content()
    }
}

/** A sheet from below that a tap beside it closes. */
@OptIn(androidx.compose.material3.ExperimentalMaterial3Api::class)
@Composable
fun Sheet(title: String, onClose: () -> Unit, content: @Composable androidx.compose.foundation.layout.ColumnScope.() -> Unit) {
    val top = LocalForm.current.corner(36)
    androidx.compose.material3.ModalBottomSheet(
        onClose,
        sheetState = androidx.compose.material3.rememberModalBottomSheetState(skipPartiallyExpanded = true),
        shape = RoundedCornerShape(topStart = top, topEnd = top),
        containerColor = MaterialTheme.colorScheme.surfaceContainerLow,
    ) { SheetBody(title, content) }
}

@Composable
fun SheetBody(title: String, content: @Composable androidx.compose.foundation.layout.ColumnScope.() -> Unit) {
    Column(
        Modifier.fillMaxWidth().padding(horizontal = 18.dp).padding(bottom = 20.dp).imePadding().verticalScroll(rememberScrollState()),
        Arrangement.spacedBy(14.dp),
    ) {
        Text(title, Modifier.padding(start = 4.dp).semantics { heading() }, style = MaterialTheme.typography.headlineSmall)
        content()
    }
}
