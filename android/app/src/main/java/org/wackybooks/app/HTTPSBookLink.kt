package org.wackybooks.app

import android.net.Uri

/** A book route can use the active site or the exact origin bound into the APK. */
internal data class HTTPSBookLink(val site:Site,val id:Long){
    val route:String get()="read/$id"
    companion object {
        private val bookPath=Regex("/open/book/([1-9][0-9]*)")
        fun parse(uri:Uri?,activeOrigin:String?,boundHost:String?):HTTPSBookLink? {
            if(uri?.scheme!="https" || !uri.isHierarchical)return null
            val authority=uri.encodedAuthority ?: return null
            val site=runCatching {Site("https://$authority")}.getOrNull() ?: return null
            val match=bookPath.matchEntire(uri.encodedPath.orEmpty()) ?: return null
            val id=match.groupValues[1].toLongOrNull() ?: return null
            val bound=boundHost?.takeUnless {it=="disabled.invalid"}?.let {runCatching {Site("https://$it").origin}.getOrNull()}
            if(site.origin!=activeOrigin && site.origin!=bound)return null
            return HTTPSBookLink(site,id)
        }
    }
}
