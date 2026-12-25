package org.pyfold.yolovpn.design

import androidx.compose.ui.platform.LocalContext
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.spring
import androidx.compose.foundation.background
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Shapes
import androidx.compose.material3.Typography
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.Font
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

/** How round and how dense everything is. */
@Immutable
data class Form(val corners: Float = 1f, val density: Float = 1f) {
    fun corner(dp: Int): Dp = (dp * corners).dp
    fun shape(dp: Int) = RoundedCornerShape(corner(dp))
    fun space(dp: Int): Dp = (dp * density).dp
}

val LocalForm = staticCompositionLocalOf { Form() }

/** The springs of the whole app: movement may bounce a little, colours never do. */
object Motion {
    fun <T> move() = spring<T>(dampingRatio = 0.72f, stiffness = 420f)
    fun <T> press() = spring<T>(dampingRatio = 0.6f, stiffness = 900f)
    fun <T> fade() = spring<T>(dampingRatio = 1f, stiffness = Spring.StiffnessMediumLow)
}

/** The wide letters of titles. Everything small stays in the font of the phone. */
private val unbounded = FontFamily(Font(R.font.unbounded, FontWeight.Bold))
val Wide: FontFamily get() = if (Design.material) FontFamily.Default else unbounded

/** The colour of outlines: black on paint, light where everything around is black. */
val LocalLine = staticCompositionLocalOf { Ink }

private data class Coat(val seed: Color, val dark: Boolean, val amoled: Boolean)

private val LocalCoat = staticCompositionLocalOf { Coat(Color(0xFF6750A4), false, false) }

/** Gives the screen called [key] its own wall. Cards keep their colours. */
@Composable
fun Wall(key: String, content: @Composable () -> Unit) {
    val coat = LocalCoat.current
    val wall by animateColorAsState(remember(coat, key, Design.material) { paper(coat.seed, coat.dark, coat.amoled, key) }, Motion.fade(), label = "wall")
    MaterialTheme(MaterialTheme.colorScheme.copy(background = wall, surface = wall)) {
        Box(Modifier.fillMaxSize().background(wall), propagateMinConstraints = true) { content() }
    }
}

private val type = Typography(
    displaySmall = TextStyle(fontSize = 32.sp, lineHeight = 40.sp, fontWeight = FontWeight.Bold, fontFamily = unbounded, letterSpacing = (-0.8).sp),
    headlineLarge = TextStyle(fontSize = 27.sp, lineHeight = 34.sp, fontWeight = FontWeight.Bold, fontFamily = unbounded, letterSpacing = (-0.6).sp),
    headlineSmall = TextStyle(fontSize = 20.sp, lineHeight = 27.sp, fontWeight = FontWeight.Bold, fontFamily = unbounded, letterSpacing = (-0.4).sp),
    titleLarge = TextStyle(fontSize = 17.sp, lineHeight = 24.sp, fontWeight = FontWeight.Bold, fontFamily = unbounded, letterSpacing = (-0.3).sp),
    titleMedium = TextStyle(fontSize = 17.sp, lineHeight = 23.sp, fontWeight = FontWeight.SemiBold),
    titleSmall = TextStyle(fontSize = 13.sp, lineHeight = 19.sp, fontWeight = FontWeight.Bold, fontFamily = unbounded),
    bodyLarge = TextStyle(fontSize = 17.sp, lineHeight = 24.sp),
    bodyMedium = TextStyle(fontSize = 15.sp, lineHeight = 20.sp),
    bodySmall = TextStyle(fontSize = 13.sp, lineHeight = 18.sp),
    labelLarge = TextStyle(fontSize = 16.sp, lineHeight = 22.sp, fontWeight = FontWeight.SemiBold),
    labelMedium = TextStyle(fontSize = 13.sp, lineHeight = 17.sp, fontWeight = FontWeight.Medium),
    labelSmall = TextStyle(fontSize = 12.sp, lineHeight = 16.sp, fontWeight = FontWeight.Medium),
)

/** The letters the apps had before. */
private val calmType = Typography(
    displaySmall = TextStyle(fontSize = 40.sp, lineHeight = 46.sp, fontWeight = FontWeight.SemiBold, letterSpacing = (-0.6).sp),
    headlineLarge = TextStyle(fontSize = 34.sp, lineHeight = 40.sp, fontWeight = FontWeight.SemiBold, letterSpacing = (-0.4).sp),
    headlineSmall = TextStyle(fontSize = 25.sp, lineHeight = 31.sp, fontWeight = FontWeight.SemiBold, letterSpacing = (-0.2).sp),
    titleLarge = TextStyle(fontSize = 21.sp, lineHeight = 27.sp, fontWeight = FontWeight.SemiBold),
    titleMedium = TextStyle(fontSize = 18.sp, lineHeight = 24.sp, fontWeight = FontWeight.Medium),
    titleSmall = TextStyle(fontSize = 15.sp, lineHeight = 20.sp, fontWeight = FontWeight.Medium),
    bodyLarge = TextStyle(fontSize = 17.sp, lineHeight = 24.sp),
    bodyMedium = TextStyle(fontSize = 15.sp, lineHeight = 20.sp),
    bodySmall = TextStyle(fontSize = 13.sp, lineHeight = 18.sp),
    labelLarge = TextStyle(fontSize = 16.sp, lineHeight = 22.sp, fontWeight = FontWeight.SemiBold),
    labelMedium = TextStyle(fontSize = 13.sp, lineHeight = 17.sp, fontWeight = FontWeight.Medium),
    labelSmall = TextStyle(fontSize = 12.sp, lineHeight = 16.sp, fontWeight = FontWeight.Medium),
)

@Composable
fun YoloTheme(
    seed: Color = Color(0xFF6750A4),
    dark: Boolean = isSystemInDarkTheme(),
    amoled: Boolean = false,
    form: Form = Form(),
    content: @Composable () -> Unit,
) {
    val context = LocalContext.current
    remember { Design.load(context) }
    val material = Design.material
    val colors = remember(seed, dark, amoled, material) { scheme(seed, dark, amoled).also { Design.colors = it } }
    val background = animateColorAsState(colors.background, Motion.fade(), label = "background").value
    MaterialTheme(
        colorScheme = colors.copy(background = background, surface = background),
        typography = if (material) calmType else type,
        shapes = Shapes(form.shape(10), form.shape(14), form.shape(20), form.shape(28), form.shape(36)),
    ) {
        CompositionLocalProvider(LocalForm provides form, LocalCoat provides Coat(seed, dark, amoled), LocalLine provides if (material) colors.outline else if (dark) Color(0xFFEDEDED) else Ink, androidx.compose.material3.LocalContentColor provides colors.onBackground, content = content)
    }
}
