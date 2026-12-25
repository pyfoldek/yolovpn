package org.pyfold.yolovpn.design

import androidx.compose.material3.ColorScheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.luminance
import kotlin.math.PI
import kotlin.math.abs
import kotlin.math.atan2
import kotlin.math.cbrt
import kotlin.math.cos
import kotlin.math.hypot
import kotlin.math.pow
import kotlin.math.sin

/** A hue of OKLCH with the most colour it may have. Tones are those of Material: 0 is black, 100 is white. */
class Tones(private val hue: Double, private val chroma: Double) {
    operator fun invoke(tone: Int): Color {
        val y = if (tone > 8) ((tone + 16) / 116.0).pow(3) else tone / 903.3
        val l = cbrt(y)
        var c = chroma
        // what the screen can't show loses colour, not lightness
        while (true) {
            val rgb = linear(l, c)
            if (c < 0.002 || rgb.all { it in -0.0005..1.0005 }) {
                return Color(encode(rgb[0]), encode(rgb[1]), encode(rgb[2]))
            }
            c -= 0.002
        }
    }

    private fun linear(l: Double, c: Double): DoubleArray {
        val a = c * cos(hue)
        val b = c * sin(hue)
        val x = (l + 0.3963377774 * a + 0.2158037573 * b).pow(3)
        val y = (l - 0.1055613458 * a - 0.0638541728 * b).pow(3)
        val z = (l - 0.0894841775 * a - 1.2914855480 * b).pow(3)
        return doubleArrayOf(
            4.0767416621 * x - 3.3077115913 * y + 0.2309699292 * z,
            -1.2684380046 * x + 2.6097574011 * y - 0.3413193965 * z,
            -0.0041960863 * x - 0.7034186147 * y + 1.7076147010 * z,
        )
    }

    private fun encode(v: Double): Float {
        val c = v.coerceIn(0.0, 1.0)
        return (if (c <= 0.0031308) 12.92 * c else 1.055 * c.pow(1 / 2.4) - 0.055).toFloat()
    }
}

private fun decode(v: Float) = if (v <= 0.04045f) v / 12.92 else ((v + 0.055) / 1.055).pow(2.4)

/** Hue and chroma of a colour. */
fun oklch(c: Color): Pair<Double, Double> {
    val r = decode(c.red)
    val g = decode(c.green)
    val b = decode(c.blue)
    val l = cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b)
    val m = cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b)
    val s = cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b)
    val x = 1.9779984951 * l - 2.4285922050 * m + 0.4505937099 * s
    val y = 0.0259040371 * l + 0.7827717662 * m - 0.8086757660 * s
    return atan2(y, x) to hypot(x, y)
}

/** A colour of this [hue] in degrees, strong enough to build a palette on. */
fun hued(hue: Float): Color = Tones(hue * PI / 180, 0.17)(55)

/** Black of every outline and of the words on bright paint. */
val Ink = Color(0xFF141414)

/** The flat paints of neobrutalism, by hue in OKLCH. All are light enough for black words. */
object Paint {
    private val hues = listOf(38.0, 72.0, 118.0, 148.0, 232.0, 295.0, 330.0)
    private val tones = listOf(74, 82, 88, 90, 80, 75, 82)
    private val strength = listOf(0.18, 0.15, 0.17, 0.12, 0.13, 0.15, 0.15)
    private val bright: List<Color> = hues.indices.map { Tones(hues[it] * PI / 180, strength[it])(tones[it]) }
    private val pale: List<Color> = hues.map { Tones(it * PI / 180, 0.06)(90) }

    /** In the calm look the same paints are pastel. */
    val all: List<Color> get() = if (Design.material) pale else bright

    /** The same paint for a whole screen: never so deep that small print gets lost on it. */
    fun wall(paint: Color): Color = bright.indexOf(paint).let { if (it < 0) paint else Tones(hues[it] * PI / 180, 0.16)(maxOf(tones[it], 80)) }

    private fun far(a: Double, b: Double): Double = abs((a - b + 540) % 360 - 180)

    /** The paints from the farthest from [hue] (in radians) to the nearest. */
    fun away(hue: Double): List<Color> {
        val h = (hue * 180 / PI + 360) % 360
        return hues.indices.sortedByDescending { far(hues[it], h) }.map { bright[it] }
    }

    /** The same thing always gets the same paint. */
    fun of(key: Int): Color = all[Math.floorMod(key * 31 + 3, all.size)]
}

/** What is written on [back]: black on bright paint, else [other]. */
fun inkOn(back: Color, other: Color): Color = if (back.luminance() > 0.36f) Ink else other

private val mine = Regex("^Y[Oo][Ll][Oo]|Внешний|^Вид$|Оформление|Appearance|Look|^Home|^Hub|^Today")

/** The colour behind a screen called [key]. It never meets the colours of the cards on it. */
fun paper(seed: Color, dark: Boolean, amoled: Boolean, key: String): Color {
    val own = scheme(seed, dark, amoled).background
    if (Design.material) return own
    val (hue, chroma) = oklch(seed)
    // the first screen and the one where the colour is chosen show that very colour
    if (dark || chroma < 0.02 || mine.containsMatchIn(key)) return own
    // the three farthest paints are the cards, the nearest one is the seed itself
    val free = Paint.away(hue).drop(3).dropLast(1)
    val i = Math.floorMod(key.hashCode(), free.size + 1)
    return if (i == 0) own else Paint.wall(free[i - 1])
}

fun scheme(seed: Color, dark: Boolean, amoled: Boolean): ColorScheme {
    if (Design.material) return calm(seed, dark, amoled)
    val (hue, chroma) = oklch(seed)
    val grey = chroma < 0.02
    val main = Tones(hue, if (grey) 0.0 else chroma.coerceIn(0.13, 0.20))
    val soft = Tones(hue, if (grey) 0.0 else 0.035)
    val neutral = Tones(hue, if (grey) 0.0 else 0.008)
    val red = Tones(29 * PI / 180, 0.17)
    val (first, second, third) = Paint.away(hue)
    val coral = Tones(33 * PI / 180, 0.17)(74)
    return if (dark) {
        darkColorScheme(
            primary = main(80), onPrimary = Ink, primaryContainer = first, onPrimaryContainer = Ink, inversePrimary = main(34),
            secondary = second, onSecondary = Ink, secondaryContainer = second, onSecondaryContainer = Ink,
            tertiary = third, onTertiary = Ink, tertiaryContainer = third, onTertiaryContainer = Ink,
            background = if (amoled) Color.Black else neutral(9), onBackground = neutral(96),
            surface = if (amoled) Color.Black else neutral(9), onSurface = neutral(96),
            surfaceVariant = soft(28), onSurfaceVariant = soft(80), surfaceTint = main(80),
            inverseSurface = neutral(96), inverseOnSurface = Ink,
            error = red(80), onError = Ink, errorContainer = coral, onErrorContainer = Ink,
            outline = soft(64), outlineVariant = soft(34), scrim = Color.Black,
            surfaceBright = neutral(28), surfaceDim = neutral(6),
            surfaceContainerLowest = neutral(if (amoled) 0 else 6), surfaceContainerLow = neutral(if (amoled) 8 else 13),
            surfaceContainer = neutral(if (amoled) 11 else 16), surfaceContainerHigh = neutral(if (amoled) 16 else 22),
            surfaceContainerHighest = neutral(if (amoled) 21 else 27),
        )
    } else {
        // black and white have no colour to paint the wall with, so it is that of paper
        val wall = if (grey) Color(0xFFF1ECE0) else Tones(hue, if ((hue * 180 / PI + 360) % 360 in 155.0..260.0) 0.10 else 0.15)(80)
        lightColorScheme(
            primary = main(33), onPrimary = Color.White, primaryContainer = first, onPrimaryContainer = Ink, inversePrimary = main(80),
            secondary = soft(28), onSecondary = Color.White, secondaryContainer = second, onSecondaryContainer = Ink,
            tertiary = Tones(hue + PI / 3, if (grey) 0.0 else 0.12)(33), onTertiary = Color.White, tertiaryContainer = third, onTertiaryContainer = Ink,
            background = wall, onBackground = Ink, surface = wall, onSurface = Ink,
            surfaceVariant = soft(92), onSurfaceVariant = soft(28), surfaceTint = main(33),
            inverseSurface = Color(0xFF1C1C1C), inverseOnSurface = Color.White,
            error = red(36), onError = Color.White, errorContainer = coral, onErrorContainer = Ink,
            outline = soft(40), outlineVariant = soft(70), scrim = Color.Black,
            surfaceBright = Color.White, surfaceDim = soft(86),
            surfaceContainerLowest = Color.White, surfaceContainerLow = soft(95), surfaceContainer = neutral(99),
            surfaceContainerHigh = soft(95), surfaceContainerHighest = soft(90),
        )
    }
}

/** The colours of Material the apps had before. */
private fun calm(seed: Color, dark: Boolean, amoled: Boolean): ColorScheme {
    val (hue, chroma) = oklch(seed)
    val grey = chroma < 0.02
    val primary = Tones(hue, if (grey) 0.0 else chroma.coerceIn(0.12, 0.20))
    val secondary = Tones(hue, if (grey) 0.0 else 0.05)
    val tertiary = Tones(hue + PI / 3, if (grey) 0.0 else 0.10)
    val neutral = Tones(hue, if (grey) 0.0 else 0.018)
    val variant = Tones(hue, if (grey) 0.0 else 0.03)
    val error = Tones(29 * PI / 180, 0.17)
    return if (dark) {
        darkColorScheme(
            primary = primary(80), onPrimary = primary(20), primaryContainer = primary(30), onPrimaryContainer = primary(90),
            inversePrimary = primary(40),
            secondary = secondary(80), onSecondary = secondary(20), secondaryContainer = secondary(30), onSecondaryContainer = secondary(90),
            tertiary = tertiary(80), onTertiary = tertiary(20), tertiaryContainer = tertiary(30), onTertiaryContainer = tertiary(90),
            background = if (amoled) Color.Black else neutral(6), onBackground = neutral(90),
            surface = if (amoled) Color.Black else neutral(6), onSurface = neutral(90),
            surfaceVariant = variant(30), onSurfaceVariant = variant(80), surfaceTint = primary(80),
            inverseSurface = neutral(90), inverseOnSurface = neutral(20),
            error = error(80), onError = error(20), errorContainer = error(30), onErrorContainer = error(90),
            outline = variant(60), outlineVariant = variant(30), scrim = Color.Black,
            surfaceBright = neutral(24), surfaceDim = neutral(6),
            surfaceContainerLowest = neutral(if (amoled) 0 else 4), surfaceContainerLow = neutral(if (amoled) 6 else 10),
            surfaceContainer = neutral(if (amoled) 9 else 13), surfaceContainerHigh = neutral(if (amoled) 13 else 18),
            surfaceContainerHighest = neutral(if (amoled) 18 else 23),
        )
    } else {
        lightColorScheme(
            primary = primary(40), onPrimary = primary(100), primaryContainer = primary(90), onPrimaryContainer = primary(10),
            inversePrimary = primary(80),
            secondary = secondary(40), onSecondary = secondary(100), secondaryContainer = secondary(90), onSecondaryContainer = secondary(10),
            tertiary = tertiary(40), onTertiary = tertiary(100), tertiaryContainer = tertiary(90), onTertiaryContainer = tertiary(10),
            background = neutral(94), onBackground = neutral(10), surface = neutral(94), onSurface = neutral(10),
            surfaceVariant = variant(90), onSurfaceVariant = variant(30), surfaceTint = primary(40),
            inverseSurface = neutral(20), inverseOnSurface = neutral(95),
            error = error(40), onError = error(100), errorContainer = error(90), onErrorContainer = error(10),
            outline = variant(50), outlineVariant = variant(80), scrim = Color.Black,
            surfaceBright = neutral(98), surfaceDim = neutral(87),
            surfaceContainerLowest = neutral(100), surfaceContainerLow = neutral(99), surfaceContainer = neutral(98),
            surfaceContainerHigh = neutral(90), surfaceContainerHighest = neutral(87),
        )
    }
}
