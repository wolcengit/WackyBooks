package org.wackybooks.app

import android.content.Context
import java.nio.ByteBuffer

/** Saves only this application's session cookie, bound to an exact origin. */
internal object LegacySiteSessions {
    private const val maxAge=24*60*60*1000L
    private val session=Regex("wacky_session=[0-9a-f]{64}")
    private fun prefs(c:Context)=c.getSharedPreferences("legacy-site-sessions",Context.MODE_PRIVATE)
    fun save(c:Context,origin:String,cookie:String?) {
        if(cookie==null || !session.matches(cookie)){forget(c,origin);return}
        val payload=runCatching {
            val data=cookie.toByteArray(Charsets.US_ASCII)
            val buffer=ByteBuffer.allocate(8+data.size).putLong(System.currentTimeMillis()).put(data).array()
            SiteSecretBox.seal(origin,buffer)
        }.getOrNull()
        if(payload==null)forget(c,origin)
        else prefs(c).edit().putString(origin,payload).commit()
    }
    fun cookie(c:Context,origin:String):String? {
        val raw=prefs(c).getString(origin,null) ?: return null
        val value=runCatching {
            val data=ByteBuffer.wrap(SiteSecretBox.open(origin,raw))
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
