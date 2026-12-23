package org.pyfold.yolovpn.design

import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.spring
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Shapes
import androidx.compose.material3.Typography
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.remember
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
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

private val type = Typography(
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
    val colors = remember(seed, dark, amoled) { scheme(seed, dark, amoled) }
    val background = animateColorAsState(colors.background, Motion.fade(), label = "background").value
    MaterialTheme(
        colorScheme = colors.copy(background = background, surface = background),
        typography = type,
        shapes = Shapes(form.shape(10), form.shape(14), form.shape(20), form.shape(28), form.shape(36)),
    ) {
        CompositionLocalProvider(LocalForm provides form, content = content)
    }
}
