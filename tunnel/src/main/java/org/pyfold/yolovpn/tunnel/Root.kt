package org.pyfold.yolovpn.tunnel

import java.util.concurrent.TimeUnit

/** Runs scripts as root. The text goes in over stdin, so nothing of it is seen in the list of processes. */
object Root {
    class Result(val ok: Boolean, val out: String)

    fun run(script: String, seconds: Long = 40): Result {
        val p = try {
            ProcessBuilder("su").redirectErrorStream(true).start()
        } catch (e: Exception) {
            return Result(false, "На телефоне нет root")
        }
        return try {
            val out = StringBuilder()
            val reader = Thread { runCatching { p.inputStream.bufferedReader().forEachLine { synchronized(out) { out.appendLine(it) } } } }.apply { start() }
            runCatching {
                p.outputStream.bufferedWriter().use {
                    it.write(script)
                    it.write("\nexit $?\n")
                }
            }
            if (!p.waitFor(seconds, TimeUnit.SECONDS)) return Result(false, "Root не ответил. Разреши доступ в менеджере root")
            reader.join(1000)
            val text = synchronized(out) { out.toString().trim() }
            Result(p.exitValue() == 0, text.ifEmpty { if (p.exitValue() == 0) "" else "В доступе root отказано" })
        } finally {
            p.destroy()
        }
    }
}
