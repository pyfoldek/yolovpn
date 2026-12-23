package org.pyfold.yolovpn.design

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.luminance
import org.junit.Assert.assertTrue
import org.junit.Test

class PaletteTest {
    private fun contrast(a: Color, b: Color): Float {
        val x = a.luminance() + 0.05f
        val y = b.luminance() + 0.05f
        return if (x > y) x / y else y / x
    }

    /** Whatever colour is chosen, everything can be read. */
    @Test
    fun everySeedIsReadable() {
        val seeds = (0 until 360 step 15).map { Color.hsv(it.toFloat(), 0.8f, 0.8f) } + listOf(Color.Black, Color.White, Color.Gray, Color.Yellow)
        for (seed in seeds) for (dark in listOf(true, false)) for (amoled in listOf(true, false)) {
            val c = scheme(seed, dark, amoled)
            val pairs = listOf(
                c.onPrimary to c.primary, c.onPrimaryContainer to c.primaryContainer, c.onSecondaryContainer to c.secondaryContainer,
                c.onTertiaryContainer to c.tertiaryContainer, c.onSurface to c.surfaceContainerHighest, c.onSurfaceVariant to c.surfaceContainer,
                c.primary to c.background, c.onErrorContainer to c.errorContainer,
            )
            for ((ink, back) in pairs) assertTrue("$seed dark=$dark ${contrast(ink, back)}", contrast(ink, back) >= 4.5f)
        }
    }
}
