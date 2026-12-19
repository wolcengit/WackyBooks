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
    fun supported()=WebViewFeature.isFeatureSupported(WebViewFeature.MULTI_PROFILE)
    fun prepare(context:Context,site:Site,view:WebView?=null){
        if(!WebViewFeature.isFeatureSupported(WebViewFeature.MULTI_PROFILE))return
        val prefs=context.getSharedPreferences("sites",0)
        val first=prefs.getString("original",null) ?: (prefs.getString("origin",null) ?: site.origin).also {
            prefs.edit().putString("original",it).apply()
        }
        if(site.origin==first)return
        val name="books-"+MessageDigest.getInstance("SHA-256").digest(site.origin.toByteArray()).joinToString(""){"%02x".format(it)}
        if(view!=null) WebViewCompat.setProfile(view,name)
        cookies[site.origin]=ProfileStore.getInstance().getOrCreateProfile(name).cookieManager
    }
    fun manager(origin:String)=cookies[origin] ?: CookieManager.getInstance()
}
