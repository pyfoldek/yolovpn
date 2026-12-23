package org.pyfold.yolovpn.tunnel

import android.hardware.SensorEvent
import android.hardware.SensorEventListener
import android.hardware.Sensor
import android.os.SystemClock
import kotlin.math.sqrt

/** Three hard jolts in a little over a second. Walking and a drop on the sofa don't come to that. */
class Shake(private val done: () -> Unit) : SensorEventListener {
    private val jolts = ArrayDeque<Long>()
    private var last = 0L

    override fun onSensorChanged(e: SensorEvent) {
        val (x, y, z) = e.values
        if (sqrt(x * x + y * y + z * z) < 2.7f * 9.81f) return
        val now = SystemClock.elapsedRealtime()
        if (now - last < 2500 || jolts.isNotEmpty() && now - jolts.last() < 120) return
        jolts.addLast(now)
        while (now - jolts.first() > 1200) jolts.removeFirst()
        if (jolts.size >= 3) {
            jolts.clear()
            last = now
            done()
        }
    }

    override fun onAccuracyChanged(s: Sensor?, accuracy: Int) = Unit
}
