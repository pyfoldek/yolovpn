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

    @Synchronized
    fun load(): Settings {
        if (!file.baseFile.exists()) return Settings()
        return try {
            val b = file.readFully()
            val cipher = Cipher.getInstance(MODE)
            cipher.init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(128, b, 0, 12))
            json.decodeFromString(Settings.serializer(), String(cipher.doFinal(b, 12, b.size - 12)))
        } catch (e: Exception) {
            // never overwrite what could not be read: it may be readable again
            file.baseFile.copyTo(File(file.baseFile.path + ".unreadable"), overwrite = true)
            Settings()
        }
    }

    @Synchronized
    fun save(s: Settings) {
        val cipher = Cipher.getInstance(MODE)
        cipher.init(Cipher.ENCRYPT_MODE, key())
        val body = cipher.doFinal(json.encodeToString(Settings.serializer(), s).toByteArray())
        val out = file.startWrite()
        try {
            out.write(cipher.iv)
            out.write(body)
            file.finishWrite(out)
        } catch (e: Exception) {
            file.failWrite(out)
            throw e
        }
    }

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
