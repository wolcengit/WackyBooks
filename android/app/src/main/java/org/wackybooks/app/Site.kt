package org.wackybooks.app

import android.net.Uri
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URI
import java.net.URL
import java.util.Locale

/** A single root origin, shared by WebView, downloads and the media service. */
class Site(address: String) {
    val origin: String
    val cleartext: Boolean
    init {
        val url = URI(address.trim())
        val host = requireNotNull(url.host).lowercase(Locale.ROOT)
        require(url.rawUserInfo == null && url.rawQuery == null && url.rawFragment == null &&
            url.rawPath in listOf("", "/") && (url.port == -1 || url.port in 1..65535))
        cleartext = url.scheme == "http"
        if (cleartext) {
            val parts = host.split('.')
            require(parts.size == 4 && parts.all { it.toIntOrNull() in 0..255 && it == it.toInt().toString() })
            require(parts[0] == "10" || parts[0] == "127" ||
                parts[0] == "192" && parts[1] == "168" || parts[0] == "172" && parts[1].toInt() in 16..31)
        } else require(url.scheme == "https")
        val port = url.port.takeUnless { it == -1 || it == if (cleartext) 80 else 443 }
        origin = url.scheme + "://" + host + (port?.let { ":$it" } ?: "")
    }

    fun owns(uri: Uri): Boolean = runCatching {
        val target = URI(uri.toString())
        target.rawUserInfo == null && Site("${target.scheme}://${target.rawAuthority}").origin == origin
    }.getOrDefault(false)

    fun cookie() = SiteProfiles.manager(origin).getCookie(origin)?.split(';')
        ?.map { it.trim() }?.firstOrNull { it.startsWith("wacky_session=") }

    fun connect(path: String, cookie: String? = null, ticket: String? = null): HttpURLConnection {
        require(path.startsWith("/api/"))
        return (URL(origin + path).openConnection() as HttpURLConnection).apply {
            instanceFollowRedirects = false
            connectTimeout = 10000
            readTimeout = 20000
            if (cookie != null) setRequestProperty("Cookie", cookie)
            if (ticket != null) setRequestProperty("Authorization", "Bearer $ticket")
        }
    }

    fun json(path: String, body: JSONObject? = null, ticket: String? = null, cookie: String? = null): JSONObject {
        val c = connect(path, cookie, ticket)
        try {
            if (body != null) {
                c.setRequestProperty("Content-Type", "application/json")
                c.doOutput = true
                c.outputStream.use { it.write(body.toString().toByteArray()) }
            }
            val status = c.responseCode
            if (status !in 200..299 && status != 409) throw ResponseError(status)
            val stream = if (status == 409) c.errorStream else c.inputStream
            val raw=stream.bufferedReader().use { it.readText() }
            if(status in 200..299 && raw.trim()=="true") return JSONObject().put("ok",true)
            return JSONObject(raw)
        } finally { c.disconnect() }
    }
}
class ResponseError(val status: Int) : Exception("HTTP $status")
