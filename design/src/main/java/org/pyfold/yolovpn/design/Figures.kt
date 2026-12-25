package org.pyfold.yolovpn.design

import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Matrix
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.clipPath
import androidx.compose.ui.unit.dp
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.graphics.shapes.CornerRounding
import androidx.graphics.shapes.Morph
import androidx.graphics.shapes.RoundedPolygon
import androidx.graphics.shapes.circle
import androidx.graphics.shapes.rectangle
import androidx.graphics.shapes.star

object Figures {
    val names = listOf("flower" to "Цветок", "clover" to "Клевер", "cookie" to "Печенье", "sun" to "Солнце", "circle" to "Круг", "square" to "Квадрат")

    // the widgets are drawn away from the main thread
    private val made = java.util.concurrent.ConcurrentHashMap<String, RoundedPolygon>()

    operator fun get(name: String): RoundedPolygon = made.getOrPut(name) {
        when (name) {
            "clover" -> RoundedPolygon.star(4, innerRadius = 0.62f, rounding = CornerRounding(0.42f), innerRounding = CornerRounding(0.12f))
            "cookie" -> RoundedPolygon.star(12, innerRadius = 0.88f, rounding = CornerRounding(0.2f), innerRounding = CornerRounding(0.2f))
            "sun" -> RoundedPolygon.star(16, innerRadius = 0.82f, rounding = CornerRounding(0.06f), innerRounding = CornerRounding(0.06f))
            "circle" -> RoundedPolygon.circle(12)
            "square" -> RoundedPolygon.rectangle(1.72f, 1.72f, CornerRounding(0.56f))
            else -> RoundedPolygon.star(8, innerRadius = 0.78f, rounding = CornerRounding(0.24f), innerRounding = CornerRounding(0.2f))
        }
    }
}

/** Draws [morph] at [progress] into a box of [size] pixels. */
private fun Morph.into(path: Path, progress: Float, size: Float) {
    path.rewind()
    asCubics(progress).forEachIndexed { i, c ->
        if (i == 0) path.moveTo(c.anchor0X, c.anchor0Y)
        path.cubicTo(c.control0X, c.control0Y, c.control1X, c.control1Y, c.anchor1X, c.anchor1Y)
    }
    path.close()
    val m = Matrix()
    m.translate(size / 2, size / 2)
    m.scale(size / 2, size / 2)
    path.transform(m)
}

/** A figure that flows into the next one when [name] changes, and turns slowly while [turning]. */
@Composable
fun FigureBox(
    name: String,
    color: Color,
    modifier: Modifier = Modifier,
    halo: Color = Color.Transparent,
    turning: Boolean = false,
    label: String = "",
    onClick: (() -> Unit)? = null,
    content: @Composable () -> Unit = {},
) {
    var from by remember { mutableStateOf(name) }
    var to by remember { mutableStateOf(name) }
    val progress = remember { Animatable(1f) }
    LaunchedEffect(name) {
        if (name != to) {
            from = to
            to = name
            progress.snapTo(0f)
            progress.animateTo(1f, spring(0.62f, 160f))
        }
    }
    val morph = remember(from, to) { Morph(Figures[from], Figures[to]) }
    val paint by animateColorAsState(color, Motion.fade(), label = "color")
    val turn = if (turning) {
        rememberInfiniteTransition(label = "turn").animateFloat(0f, 360f, infiniteRepeatable(tween(9000, easing = LinearEasing)), label = "angle")
    } else {
        null
    }
    val path = remember { Path() }
    val line = LocalLine.current
    val source = remember { MutableInteractionSource() }
    var m = modifier.aspectRatio(1f)
    if (onClick != null) {
        m = m.springy(source, 0.93f).clickable(source, null, role = Role.Button, onClick = onClick).semantics { contentDescription = label }
    }
    Box(
        m.drawBehind {
            val angle = turn?.value ?: 0f
            drawContext.canvas.save()
            drawContext.transform.rotate(angle, center)
            if (halo != Color.Transparent) {
                morph.into(path, progress.value, size.minDimension)
                drawPath(path, halo)
            }
            val inner = size.minDimension * if (halo != Color.Transparent) 0.84f else 1f
            morph.into(path, progress.value, inner)
            path.translate(Offset((size.width - inner) / 2, (size.height - inner) / 2))
            drawPath(path, paint)
            if (paint.alpha > 0.1f && !Design.material) {
                val w = minOf(2.dp.toPx(), inner * 0.1f)
                clipPath(path) { drawPath(path, line, style = Stroke(w * 2)) }
            }
            drawContext.canvas.restore()
        },
        Alignment.Center,
    ) { content() }
}

/** The outline of a figure around the origin, one unit in radius. */
fun figurePath(name: String): Path = Path().also { path ->
    Figures[name].cubics.forEachIndexed { i, c ->
        if (i == 0) path.moveTo(c.anchor0X, c.anchor0Y)
        path.cubicTo(c.control0X, c.control0Y, c.control1X, c.control1Y, c.anchor1X, c.anchor1Y)
    }
    path.close()
}
