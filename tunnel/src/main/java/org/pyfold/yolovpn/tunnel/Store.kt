package org.pyfold.yolovpn.tunnel

import android.content.Context
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.AtomicFile
import java.io.File
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/** One file, encrypted with a key that does not leave the Keystore. Written by the screens, read by the tunnel too. */
class Store(context: Context) {
    private val file = AtomicFile(File(context.noBackupFilesDir, "settings"))
    private val notes = AtomicFile(File(context.noBackupFilesDir, "networks"))

    /** What the tunnel has learned about networks. Only the tunnel uses it. */
    fun lessons(): String = runCatching { open(notes) }.getOrDefault("")
    fun lessons(text: String) {
        runCatching { seal(notes, text) }
    }

    private fun open(f: AtomicFile): String {
        val b = f.readFully()
        val cipher = Cipher.getInstance(MODE)
        cipher.init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(128, b, 0, 12))
        return String(cipher.doFinal(b, 12, b.size - 12))
    }

    private fun seal(f: AtomicFile, text: String) {
        val cipher = Cipher.getInstance(MODE)
        cipher.init(Cipher.ENCRYPT_MODE, key())
        val body = cipher.doFinal(text.toByteArray())
        val out = f.startWrite()
        try {
            out.write(cipher.iv)
            out.write(body)
            f.finishWrite(out)
        } catch (e: Exception) {
            f.failWrite(out)
            throw e
        }
    }

    @Synchronized
    fun load(): Settings {
        if (!file.baseFile.exists()) return Settings()
        return try {
            json.decodeFromString(Settings.serializer(), open(file))
        } catch (e: Exception) {
            // never overwrite what could not be read: it may be readable again
            file.baseFile.copyTo(File(file.baseFile.path + ".unreadable"), overwrite = true)
            Settings()
        }
    }

    @Synchronized
    fun save(s: Settings) = seal(file, json.encodeToString(Settings.serializer(), s))

    private fun key(): SecretKey {
        val ks = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        (ks.getKey(ALIAS, null) as? SecretKey)?.let { return it }
        return KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore").run {
            init(
                KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                    .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                    .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                    .setKeySize(256)
                    .build(),
            )
            generateKey()
        }
    }

    private companion object {
        const val ALIAS = "settings"
        const val MODE = "AES/GCM/NoPadding"
    }
}
