package org.wackybooks.app

import android.net.Uri
import androidx.media3.common.C
import androidx.media3.datasource.BaseDataSource
import androidx.media3.datasource.DataSpec
import java.io.IOException
import java.io.InputStream
import java.net.HttpURLConnection

/** Each opened stream is bound to one site and track, including range reopens. */
@androidx.media3.common.util.UnstableApi
class AudioSource(
    private val site: Site,
    private val path: String,
    private val authorize: () -> String,
    private val useCookie: Boolean = false,
    private val renew: (() -> String)? = null
) : BaseDataSource(true) {
    private var connection: HttpURLConnection? = null
    private var stream: InputStream? = null
    override fun getUri(): Uri? = connection?.let { Uri.parse(site.origin + path) }

    override fun open(spec: DataSpec): Long {
        transferInitializing(spec)
        try {
            fun request(grant: String): HttpURLConnection {
                val c = if (useCookie) site.connect(path, cookie=grant) else site.connect(path, ticket=grant)
                connection=c
                c.setRequestProperty("Accept-Encoding", "identity")
                if (spec.position > 0 || spec.length != C.LENGTH_UNSET.toLong()) {
                    val end = if (spec.length < 0) "" else (spec.position + spec.length - 1).toString()
                    c.setRequestProperty("Range", "bytes=${spec.position}-$end")
                }
                return c
            }
            var c=request(authorize())
            if(c.responseCode==401 && renew!=null){c.disconnect();c=request(renew.invoke())}
            if (c.responseCode !in listOf(200, 206)) throw ResponseError(c.responseCode)
            if (spec.position > 0 && c.responseCode != 206) throw IOException("Range unavailable")
            stream = c.inputStream
            transferStarted(spec)
            return if (spec.length >= 0) spec.length else c.contentLengthLong
        } catch (e: Exception) {
            close()
            throw IOException("Cannot open audio stream", e)
        }
    }

    override fun read(buffer: ByteArray, offset: Int, length: Int): Int {
        if (length == 0) return 0
        val count = requireNotNull(stream).read(buffer, offset, length)
        if (count > 0) bytesTransferred(count)
        return count
    }

    override fun close() {
        try {
            stream?.close()
        } finally {
            if (stream != null) transferEnded()
            stream = null
            connection?.disconnect()
            connection = null
        }
    }
}
