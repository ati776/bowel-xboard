package com.github.oboo.moho.internal.droidvpn

import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

fun makePasswordVault(): PasswordVault = AndroidPasswordVault

private object AndroidPasswordVault : PasswordVault {
    private const val alias = "com.dashuiniu.Pro.xboard.password.v1"
    private const val provider = "AndroidKeyStore"
    private const val nonceSize = 12

    @Synchronized
    private fun key(create: Boolean): SecretKey {
        val store = KeyStore.getInstance(provider).apply { load(null) }
        store.getKey(alias, null)?.let { return it as SecretKey }
        check(create && !store.containsAlias(alias)) { "Password key unavailable" }
        val spec = KeyGenParameterSpec.Builder(alias, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
            .setKeySize(256)
            .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
            .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
            .build()
        return KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, provider).run {
            init(spec)
            generateKey()
        }
    }

    override fun seal(plain: ByteArray): ByteArray {
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.ENCRYPT_MODE, key(true))
        val nonce = cipher.iv
        check(nonce.size == nonceSize)
        return nonce + cipher.doFinal(plain)
    }

    override fun open(blob: ByteArray): ByteArray {
        require(blob.size >= nonceSize + 16)
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.DECRYPT_MODE, key(false), GCMParameterSpec(128, blob, 0, nonceSize))
        return cipher.doFinal(blob, nonceSize, blob.size - nonceSize)
    }
}
