package org.wackybooks.app

import android.content.Context
import android.net.Uri
import java.nio.ByteBuffer
import java.security.MessageDigest

/** Only a pending verifier is stored. The returned authorization code stays in memory. */
internal object MobileLoginState {
    const val maxAgeMs=600000L
    val validCode=Regex("[A-Za-z0-9]{8}")
    data class Pending(val origin:String,val verifier:String,val started:Long){
        val challenge:String get()=MessageDigest.getInstance("SHA-256").digest(verifier.toByteArray()).joinToString(""){"%02x".format(it)}
        fun fresh(now:Long=System.currentTimeMillis())=now-started in 0..maxAgeMs
        fun code(uri:Uri?):String? = uri?.takeIf {it.scheme=="wackybooks" && it.host=="oidc" &&
            it.getQueryParameter("challenge")==challenge}?.getQueryParameter("code")?.takeIf(validCode::matches)
    }
    private fun prefs(c:Context)=c.getSharedPreferences("mobile-login-pending",Context.MODE_PRIVATE)
    private fun binding(origin:String)="oidc-verifier:$origin"
    fun save(c:Context,pending:Pending):Boolean = runCatching {
        val bytes=pending.verifier.toByteArray(Charsets.US_ASCII)
        val payload=ByteBuffer.allocate(8+bytes.size).putLong(pending.started).put(bytes).array()
        prefs(c).edit().putString(pending.origin,SiteSecretBox.seal(binding(pending.origin),payload)).commit()
    }.getOrDefault(false)
    fun load(c:Context,origin:String):Pending? {
        val raw=prefs(c).getString(origin,null)?:return null
        val pending=runCatching {
            val data=ByteBuffer.wrap(SiteSecretBox.open(binding(origin),raw))
            val started=data.getLong()
            val verifier=ByteArray(data.remaining()).also {data.get(it)}.toString(Charsets.US_ASCII)
            require(verifier.matches(Regex("[0-9a-f-]{72}")))
            Pending(origin,verifier,started).takeIf {it.fresh()}
        }.getOrNull()
        if(pending==null)forget(c,origin)
        return pending
    }
    fun forget(c:Context,origin:String) {prefs(c).edit().remove(origin).commit()}
}
