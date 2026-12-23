package org.pyfold.yolovpn.design

import androidx.annotation.DrawableRes
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.foundation.background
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
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Shape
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
    color: Color = MaterialTheme.colorScheme.primaryContainer,
    ink: Color = MaterialTheme.colorScheme.onPrimaryContainer,
    size: Dp = 44.dp,
) {
    Box(modifier.size(size).clip(LocalForm.current.shape((size.value * 0.32f).toInt())).background(color), Alignment.Center) {
        Glyph(id, tint = ink, size = size * 0.55f)
    }
}

/** The round floating button in the corners of a screen. */
@Composable
fun RoundButton(@DrawableRes id: Int, label: String, modifier: Modifier = Modifier, color: Color = MaterialTheme.colorScheme.surfaceContainerHigh, onClick: () -> Unit) {
    val source = remember { MutableInteractionSource() }
    Box(
        modifier.springy(source, 0.88f).size(52.dp).clip(CircleShape).background(color)
            .clickable(source, null, role = Role.Button, onClick = onClick)
            .semantics { contentDescription = label },
        Alignment.Center,
    ) { Glyph(id, size = 26.dp) }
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
                color = MaterialTheme.colorScheme.primary,
                style = MaterialTheme.typography.titleSmall,
            )
        }
        Column(
            Modifier.fillMaxWidth().clip(form.shape(28)).background(MaterialTheme.colorScheme.surfaceContainer).padding(vertical = form.space(6)),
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
private fun Knob(on: Boolean) {
    val c = MaterialTheme.colorScheme
    val x by animateDpAsState(if (on) 24.dp else 6.dp, Motion.move(), label = "x")
    val size by animateDpAsState(if (on) 26.dp else 20.dp, Motion.move(), label = "size")
    val track by animateColorAsState(if (on) c.primary else c.surfaceContainerHighest, Motion.fade(), label = "track")
    val thumb by animateColorAsState(if (on) c.onPrimary else c.outline, Motion.fade(), label = "thumb")
    Box(Modifier.size(54.dp, 34.dp).clip(CircleShape).background(track), Alignment.CenterStart) {
        Box(Modifier.offset(x = x).size(size).clip(CircleShape).background(thumb), Alignment.Center) {
            if (on) Glyph(R.drawable.ic_check, tint = c.primary, size = 18.dp)
        }
    }
}

@Composable
fun Chip(text: String, chosen: Boolean, modifier: Modifier = Modifier, onClick: () -> Unit) {
    val c = MaterialTheme.colorScheme
    val source = remember { MutableInteractionSource() }
    val color by animateColorAsState(if (chosen) c.primary else c.surfaceContainerHighest, Motion.fade(), label = "chip")
    // what is chosen becomes rounder, as in the button groups of Material 3
    val corner by animateDpAsState(LocalForm.current.corner(if (chosen) 24 else 14), Motion.move(), label = "corner")
    Box(
        modifier.springy(source).clip(androidx.compose.foundation.shape.RoundedCornerShape(corner.coerceAtLeast(0.dp))).background(color)
            .clickable(source, null, role = Role.RadioButton, onClick = onClick)
            .defaultMinSize(minHeight = 48.dp).padding(horizontal = 18.dp),
        Alignment.Center,
    ) { Text(text, color = if (chosen) c.onPrimary else c.onSurface, style = MaterialTheme.typography.labelLarge, maxLines = 1) }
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
    val back = if (!enabled) c.surfaceContainerHigh else if (quiet) c.secondaryContainer else c.primary
    val ink = if (!enabled) c.outline else if (quiet) c.onSecondaryContainer else c.onPrimary
    Row(
        modifier.springy(source).clip(LocalForm.current.shape(24)).background(back)
            .clickable(source, null, enabled, role = Role.Button, onClick = onClick)
            .heightIn(min = 60.dp).padding(horizontal = 22.dp),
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
    color: Color = MaterialTheme.colorScheme.surfaceContainer,
    shape: Shape = LocalForm.current.shape(28),
    padding: PaddingValues = PaddingValues(18.dp),
    onClick: (() -> Unit)? = null,
    content: @Composable ColumnScope.() -> Unit,
) {
    val source = remember { MutableInteractionSource() }
    val m = if (onClick != null) {
        modifier.springy(source).clip(shape).background(color).clickable(source, null, role = Role.Button, onClick = onClick)
    } else {
        modifier.clip(shape).background(color)
    }
    Column(m.padding(padding), content = content)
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
                Modifier.clip(LocalForm.current.shape(22)).background(c.surfaceContainerHigh).heightIn(min = 58.dp).padding(horizontal = 18.dp, vertical = 14.dp),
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
