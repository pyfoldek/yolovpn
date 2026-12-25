package org.pyfold.yolovpn.design

import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.material3.LocalContentColor
import androidx.annotation.DrawableRes
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.composed
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.graphics.addOutline
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.graphics.drawscope.ContentDrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.clipPath
import androidx.compose.ui.node.CompositionLocalConsumerModifierNode
import androidx.compose.ui.node.DrawModifierNode
import androidx.compose.ui.node.ModifierNodeElement
import androidx.compose.ui.node.currentValueOf
import androidx.compose.ui.node.invalidateDraw
import androidx.compose.ui.platform.InspectorInfo
import androidx.compose.ui.draw.clip
import androidx.compose.foundation.background
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp

/** A flat piece of [color] with a black line around it: what everything here is made of. */
fun Modifier.slab(shape: Shape, color: Color): Modifier = clip(shape).background(color).let { if (color.alpha < 0.1f) it else it.outlined(shape) }

/** The line alone. */
fun Modifier.outlined(shape: Shape): Modifier = this then LineElement(shape)

private data class LineElement(val shape: Shape) : ModifierNodeElement<LineNode>() {
    override fun create() = LineNode(shape)
    override fun update(node: LineNode) {
        node.shape = shape
        node.invalidateDraw()
    }
    override fun InspectorInfo.inspectableProperties() { name = "outlined" }
}

private class LineNode(var shape: Shape) : Modifier.Node(), DrawModifierNode, CompositionLocalConsumerModifierNode {
    override fun ContentDrawScope.draw() {
        drawContent()
        if (Design.material) return
        // small things get a thinner line, or nothing would be left of them
        val w = minOf(2.dp.toPx(), size.minDimension * 0.1f)
        if (w <= 0f) return
        val o = shape.createOutline(size, layoutDirection, this)
        // half of the stroke is outside, so the outer half is cut off
        val p = Path().apply { addOutline(o) }
        clipPath(p) { drawPath(p, currentValueOf(LocalLine), style = Stroke(w * 2)) }
    }
}

/** The black bar at the bottom of the apps. */
object DockPaint {
    val back get() = Design.pick(Color(0xFF1C1C1C)) { surfaceContainerHigh }
    val rest get() = Design.pick(Color(0xFF4B4B4B)) { surfaceContainerHigh }
    val chosen get() = Design.pick(Color.White) { primary }
    fun ink(on: Boolean) = Design.pick(if (on) Ink else Color.White) { if (on) onPrimary else onSurfaceVariant }
}

/** Gives way under the finger and springs back, also when it is let go halfway. */
fun Modifier.springy(source: MutableInteractionSource, depth: Float = 0.96f): Modifier = composed {
    val pressed by source.collectIsPressedAsState()
    val scale by animateFloatAsState(if (pressed) depth else 1f, Motion.press(), label = "press")
    graphicsLayer {
        scaleX = scale
        scaleY = scale
    }
}

@Composable
fun Glyph(@DrawableRes id: Int, modifier: Modifier = Modifier, tint: Color = MaterialTheme.colorScheme.onSurface, size: Dp = 24.dp) {
    Icon(painterResource(id), null, modifier.size(size), tint)
}

/** An icon in its rounded square, as in the settings of Yologram. */
@Composable
fun Badge(
    @DrawableRes id: Int,
    modifier: Modifier = Modifier,
    color: Color = Design.pick(Paint.of(id)) { primaryContainer },
    ink: Color = inkOn(color, MaterialTheme.colorScheme.onPrimaryContainer),
    size: Dp = 44.dp,
) {
    Box(modifier.size(size).slab(LocalForm.current.shape((size.value * if (Design.material) 0.32f else 0.5f).toInt()), color), Alignment.Center) {
        Glyph(id, tint = ink, size = size * 0.55f)
    }
}

/** The round floating button in the corners of a screen. */
@Composable
fun RoundButton(@DrawableRes id: Int, label: String, modifier: Modifier = Modifier, color: Color = Design.pick(Paint.of(id)) { surfaceContainerHigh }, onClick: () -> Unit) {
    val source = remember { MutableInteractionSource() }
    Box(
        modifier.springy(source, 0.88f).size(52.dp).slab(CircleShape, color)
            .clickable(source, null, role = Role.Button, onClick = onClick)
            .semantics { contentDescription = label },
        Alignment.Center,
    ) { Glyph(id, tint = inkOn(if (color.alpha < 0.6f) Color.White else color, MaterialTheme.colorScheme.onSurface), size = 26.dp) }
}

/** Rows that belong together on one large card. */
@Composable
fun Group(modifier: Modifier = Modifier, title: String? = null, content: @Composable ColumnScope.() -> Unit) {
    val form = LocalForm.current
    Column(modifier.fillMaxWidth()) {
        if (title != null) {
            Text(
                title,
                Modifier.padding(start = 20.dp, bottom = 8.dp, top = 4.dp).semantics { heading() },
                color = MaterialTheme.colorScheme.let { if (Design.material) it.primary else it.onBackground },
                style = MaterialTheme.typography.titleSmall,
            )
        }
        Column(
            Modifier.fillMaxWidth().slab(form.shape(28), MaterialTheme.colorScheme.surfaceContainer).padding(vertical = form.space(6)),
            content = content,
        )
    }
}

@Composable
fun Line(
    title: String,
    modifier: Modifier = Modifier,
    text: String? = null,
    @DrawableRes icon: Int? = null,
    onClick: (() -> Unit)? = null,
    onLongClick: (() -> Unit)? = null,
    lead: (@Composable () -> Unit)? = null,
    end: (@Composable RowScope.() -> Unit)? = null,
) {
    val form = LocalForm.current
    val base = modifier.fillMaxWidth()
    val click = if (onClick != null) base.combinedClickable(onClick = onClick, onLongClick = onLongClick) else base
    Row(
        click.heightIn(min = form.space(68)).padding(horizontal = 18.dp, vertical = form.space(10)),
        Arrangement.spacedBy(16.dp),
        Alignment.CenterVertically,
    ) {
        if (lead != null) lead() else if (icon != null) Badge(icon)
        Column(Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.titleMedium, maxLines = 2, overflow = TextOverflow.Ellipsis)
            if (!text.isNullOrEmpty()) {
                Text(text, color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodyMedium)
            }
        }
        if (end != null) end()
    }
}

@Composable
fun Toggle(title: String, on: Boolean, text: String? = null, @DrawableRes icon: Int? = null, onChange: (Boolean) -> Unit) {
    Line(title, Modifier.toggleable(on, role = Role.Switch, onValueChange = onChange), text, icon) { Knob(on) }
}

/** The switch of Material 3 with a thumb that moves on a spring. */
@Composable
fun Knob(on: Boolean) {
    val c = MaterialTheme.colorScheme
    val x by animateDpAsState(if (on) 24.dp else 6.dp, Motion.move(), label = "x")
    val size by animateDpAsState(if (on) 26.dp else 20.dp, Motion.move(), label = "size")
    val track by animateColorAsState(if (!on) c.surfaceContainerHighest else if (Design.material) c.primary else c.primaryContainer, Motion.fade(), label = "track")
    val thumb by animateColorAsState(if (!on) c.outline else if (Design.material) c.onPrimary else Ink, Motion.fade(), label = "thumb")
    Box(Modifier.size(54.dp, 34.dp).slab(CircleShape, track), Alignment.CenterStart) {
        Box(Modifier.offset(x = x).size(size).clip(CircleShape).background(thumb), Alignment.Center) {
            if (on) Glyph(R.drawable.ic_check, tint = if (Design.material) c.primary else c.primaryContainer, size = 18.dp)
        }
    }
}

@Composable
fun Chip(text: String, chosen: Boolean, modifier: Modifier = Modifier, side: Dp = 18.dp, onClick: () -> Unit) {
    val c = MaterialTheme.colorScheme
    val source = remember { MutableInteractionSource() }
    val calm = Design.material
    val back = if (calm) { if (chosen) c.primary else c.surfaceContainerHighest } else if (chosen) c.primaryContainer else c.surfaceContainer
    val color by animateColorAsState(back, Motion.fade(), label = "chip")
    val corner by animateDpAsState(LocalForm.current.corner(if (calm && !chosen) 14 else 24), Motion.move(), label = "corner")
    Box(
        modifier.springy(source).slab(androidx.compose.foundation.shape.RoundedCornerShape(corner.coerceAtLeast(0.dp)), color)
            .clickable(source, null, role = Role.RadioButton, onClick = onClick)
            .defaultMinSize(minHeight = 48.dp).padding(horizontal = side),
        Alignment.Center,
    ) { Text(text, color = if (!chosen) c.onSurface else if (calm) c.onPrimary else c.onPrimaryContainer, style = MaterialTheme.typography.labelLarge, maxLines = 1) }
}

@Composable
fun BigButton(
    text: String,
    modifier: Modifier = Modifier,
    @DrawableRes icon: Int? = null,
    quiet: Boolean = false,
    enabled: Boolean = true,
    onClick: () -> Unit,
) {
    val c = MaterialTheme.colorScheme
    val source = remember { MutableInteractionSource() }
    val calm = Design.material
    val back = if (!enabled) c.surfaceContainerHigh else if (quiet) { if (calm) c.secondaryContainer else c.surfaceContainer } else if (calm) c.primary else c.inverseSurface
    val ink = if (!enabled) c.outline else if (quiet) { if (calm) c.onSecondaryContainer else c.onSurface } else if (calm) c.onPrimary else c.inverseOnSurface
    Row(
        modifier.springy(source).slab(LocalForm.current.shape(if (calm) 24 else 30), back)
            .clickable(source, null, enabled, role = Role.Button, onClick = onClick)
            .heightIn(min = 60.dp).padding(horizontal = 14.dp),
        Arrangement.spacedBy(10.dp, Alignment.CenterHorizontally),
        Alignment.CenterVertically,
    ) {
        if (icon != null) Glyph(icon, tint = ink)
        Text(text, color = ink, style = MaterialTheme.typography.labelLarge, textAlign = TextAlign.Center)
    }
}

/** A card that can be pressed as a whole. */
@Composable
fun Tile(
    modifier: Modifier = Modifier,
    color: Color = MaterialTheme.colorScheme.let { if (!Design.material && it.background.luminance() > 0.4f) it.secondaryContainer else it.surfaceContainer },
    shape: Shape = LocalForm.current.shape(28),
    padding: PaddingValues = PaddingValues(18.dp),
    onClick: (() -> Unit)? = null,
    content: @Composable ColumnScope.() -> Unit,
) {
    val source = remember { MutableInteractionSource() }
    val m = if (onClick != null) {
        modifier.springy(source).slab(shape, color).clickable(source, null, role = Role.Button, onClick = onClick)
    } else {
        modifier.slab(shape, color)
    }
    Readable(color) { Column(m.padding(padding), content = content) }
}

/** On a bright paint in the dark every word is black, also the quiet ones. */
@Composable
fun Readable(back: Color, content: @Composable () -> Unit) {
    val c = MaterialTheme.colorScheme
    if (Design.material || back.alpha < 0.6f || back.luminance() <= 0.36f || c.onSurface.luminance() < 0.36f) return content()
    MaterialTheme(colorScheme = c.copy(onSurface = Ink, onBackground = Ink, onSurfaceVariant = Ink.copy(alpha = 0.72f), primary = Ink, onPrimary = Color.White)) {
        CompositionLocalProvider(LocalContentColor provides Ink, content = content)
    }
}

@Composable
fun Field(
    value: String,
    hint: String,
    modifier: Modifier = Modifier,
    @DrawableRes icon: Int? = null,
    lines: Int = 1,
    keyboard: KeyboardOptions = KeyboardOptions.Default,
    look: VisualTransformation = VisualTransformation.None,
    onChange: (String) -> Unit,
) {
    val c = MaterialTheme.colorScheme
    BasicTextField(
        value,
        onChange,
        modifier.fillMaxWidth(),
        textStyle = MaterialTheme.typography.bodyLarge.copy(color = c.onSurface),
        singleLine = lines == 1,
        minLines = lines,
        maxLines = if (lines == 1) 1 else 8,
        keyboardOptions = keyboard,
        visualTransformation = look,
        cursorBrush = SolidColor(c.primary),
        decorationBox = { inner ->
            Row(
                Modifier.slab(LocalForm.current.shape(if (Design.material) 22 else 28), if (Design.material) c.surfaceContainerHigh else c.surfaceContainer).heightIn(min = 58.dp).padding(horizontal = 18.dp, vertical = 14.dp),
                Arrangement.spacedBy(12.dp),
                if (lines == 1) Alignment.CenterVertically else Alignment.Top,
            ) {
                if (icon != null) Glyph(icon, tint = c.onSurfaceVariant)
                Box(Modifier.weight(1f)) {
                    if (value.isEmpty()) Text(hint, color = c.onSurfaceVariant, style = MaterialTheme.typography.bodyLarge)
                    inner()
                }
            }
        },
    )
}
