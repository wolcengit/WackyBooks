package org.wackybooks.app

import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

internal object SiteSecretBox {
    private const val alias="wackybooks-legacy-sites-v1"
    private val key:SecretKey by lazy {
        val store=KeyStore.getInstance("AndroidKeyStore").apply {load(null)}
        store.getKey(alias,null) as? SecretKey ?: KeyGenerator.getInstance("AES","AndroidKeyStore").run {
            init(KeyGenParameterSpec.Builder(alias,KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM).setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256).build())
            generateKey()
        }
    }
    private fun cipher()=Cipher.getInstance("AES/GCM/NoPadding")
    fun seal(binding:String,bytes:ByteArray):String {
        val box=cipher();box.init(Cipher.ENCRYPT_MODE,key)
        box.updateAAD(binding.toByteArray(Charsets.UTF_8))
        require(box.iv.size==12)
        return Base64.encodeToString(box.iv+box.doFinal(bytes),Base64.NO_WRAP)
    }
    fun open(binding:String,encoded:String):ByteArray {
        val bytes=Base64.decode(encoded,Base64.NO_WRAP)
        require(bytes.size in 28..512)
        val box=cipher();box.init(Cipher.DECRYPT_MODE,key,GCMParameterSpec(128,bytes,0,12))
        box.updateAAD(binding.toByteArray(Charsets.UTF_8))
        return box.doFinal(bytes,12,bytes.size-12)
    }
}
