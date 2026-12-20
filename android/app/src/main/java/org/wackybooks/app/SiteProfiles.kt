package org.wackybooks.app

import android.content.Context
import android.webkit.CookieManager
import android.webkit.WebView
import androidx.webkit.ProfileStore
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import java.security.MessageDigest
import java.util.concurrent.ConcurrentHashMap

/** Keep the original site's default WebView storage when upgrading from 1.1. */
object SiteProfiles {
    private val cookies=ConcurrentHashMap<String,CookieManager>()
    @Volatile private var legacyOrigin:String?=null
    @Volatile private var switching=false
    fun supported()=WebViewFeature.isFeatureSupported(WebViewFeature.MULTI_PROFILE)
    fun prepare(context:Context,site:Site,view:WebView?=null){
        val prefs=context.getSharedPreferences("sites",0)
        if(!supported()){
            if(!switching && legacyOrigin==null)legacyOrigin=prefs.getString("origin",null)?:site.origin
            return
        }
        val first=prefs.getString("original",null) ?: (prefs.getString("origin",null) ?: site.origin).also {
            prefs.edit().putString("original",it).apply()
        }
        if(site.origin==first)return
        val name="books-"+MessageDigest.getInstance("SHA-256").digest(site.origin.toByteArray()).joinToString(""){"%02x".format(it)}
        if(view!=null) WebViewCompat.setProfile(view,name)
        cookies[site.origin]=ProfileStore.getInstance().getOrCreateProfile(name).cookieManager
    }
    private fun ownCookie(manager:CookieManager,origin:String)=manager.getCookie(origin)?.split(';')
        ?.map(String::trim)?.firstOrNull {it.startsWith("wacky_session=")}
    fun cookie(origin:String):String? = guardedCookie(manager(origin),origin)
    internal fun guardedCookie(jar:CookieManager,origin:String):String? {
        if(switching || legacyOrigin?.let {it!=origin}==true)return null
        return ownCookie(jar,origin)
    }
    // A cookie domain does not include the port. Empty the shared jar before
    // restoring the new origin's cookie, even for two sites on the same host.
    internal fun switchLegacy(context:Context,old:Site,target:Site,commitTarget:()->Boolean,
                              jar:CookieManager=CookieManager.getInstance(),finished:(Boolean)->Unit){
        if(switching){finished(false);return}
        val previous=guardedCookie(jar,old.origin)
        switching=true;legacyOrigin=old.origin
        LegacySiteSessions.save(context,old.origin,previous)
        jar.removeAllCookies {
            if(jar.hasCookies() || !commitTarget()){
                switching=false;finished(false);return@removeAllCookies
            }
            val session=LegacySiteSessions.cookie(context,target.origin)
            fun complete(){
                jar.flush()
                legacyOrigin=target.origin;switching=false
                finished(true)
            }
            if(session==null)complete() else jar.setCookie(target.origin,session+
                "; Path=/; HttpOnly; SameSite=Strict"+if(target.cleartext)"" else "; Secure") {success->
                    if(success)LegacySiteSessions.forget(context,target.origin)
                    complete()
                }
        }
    }
    internal fun resetLegacyGuard(){check(!switching);legacyOrigin=null}
    fun manager(origin:String)=cookies[origin] ?: CookieManager.getInstance()
}
