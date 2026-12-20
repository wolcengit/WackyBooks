package org.wackybooks.app

import android.content.Intent
import android.net.Uri
import android.webkit.WebView
import androidx.webkit.WebViewFeature

internal data class WebRuntime(val available:Boolean,val messages:Boolean,val isolatedProfiles:Boolean) {
    val offlineAvailable get() = available && messages

    companion object {
        val unavailable=WebRuntime(false,false,false)

        fun detect() = runCatching {
            if(WebView.getCurrentWebViewPackage()==null)unavailable
            else WebRuntime(true,WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER),SiteProfiles.supported())
        }.getOrDefault(unavailable)

        fun browserIntent(uri:Uri) = Intent(Intent.ACTION_VIEW, uri).apply {
            addCategory(Intent.CATEGORY_BROWSABLE)
            selector = Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_APP_BROWSER)
        }
    }
}
