package org.wackybooks.app

import android.content.Context
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import java.nio.ByteBuffer
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/** Saves only this application's session cookie, bound to an exact origin. */
internal object LegacySiteSessions {
    private const val alias="wackybooks-legacy-sites-v1"
    private const val maxAge=24*60*60*1000L
    private val session=Regex("wacky_session=[0-9a-f]{64}")
    private val key:SecretKey by lazy {
        val store=KeyStore.getInstance("AndroidKeyStore").apply {load(null)}
        store.getKey(alias,null) as? SecretKey ?: KeyGenerator.getInstance("AES","AndroidKeyStore").run {
            init(KeyGenParameterSpec.Builder(alias,KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM).setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256).build())
            generateKey()
        }
    }
    private fun prefs(c:Context)=c.getSharedPreferences("legacy-site-sessions",Context.MODE_PRIVATE)
    private fun cipher()=Cipher.getInstance("AES/GCM/NoPadding")
    fun save(c:Context,origin:String,cookie:String?) {
        if(cookie==null || !session.matches(cookie)){forget(c,origin);return}
        val payload=runCatching {
            val data=cookie.toByteArray(Charsets.US_ASCII)
            val buffer=ByteBuffer.allocate(8+data.size).putLong(System.currentTimeMillis()).put(data).array()
            val box=cipher();box.init(Cipher.ENCRYPT_MODE,key)
            box.updateAAD(origin.toByteArray(Charsets.UTF_8))
            require(box.iv.size==12)
            Base64.encodeToString(box.iv+box.doFinal(buffer),Base64.NO_WRAP)
        }.getOrNull()
        if(payload==null)forget(c,origin)
        else prefs(c).edit().putString(origin,payload).commit()
    }
    fun cookie(c:Context,origin:String):String? {
        val raw=prefs(c).getString(origin,null) ?: return null
        val value=runCatching {
            val bytes=Base64.decode(raw,Base64.NO_WRAP)
            require(bytes.size in 36..256)
            val box=cipher();box.init(Cipher.DECRYPT_MODE,key,GCMParameterSpec(128,bytes,0,12))
            box.updateAAD(origin.toByteArray(Charsets.UTF_8))
            val data=ByteBuffer.wrap(box.doFinal(bytes,12,bytes.size-12))
            val age=System.currentTimeMillis()-data.getLong()
            require(age in 0..maxAge)
            val body=ByteArray(data.remaining()).also{data.get(it)}.toString(Charsets.US_ASCII)
            body.takeIf(session::matches)
        }.getOrNull()
        if(value==null)forget(c,origin)
        return value
    }
    fun forget(c:Context,origin:String) {prefs(c).edit().remove(origin).commit()}
}
