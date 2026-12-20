package org.wackybooks.app

import androidx.media3.common.util.UnstableApi
import androidx.media3.extractor.text.Subtitle
import androidx.media3.extractor.text.webvtt.WebvttParser
import java.io.ByteArrayOutputStream
import java.io.InputStream

/** Query a text subtitle on the original media timeline, including while paused. */
@UnstableApi
internal class VideoSubtitles private constructor(private val cues:Subtitle) {
    fun text(positionMs:Long,delayMs:Long):String {
        val time=(positionMs-delayMs)*1000
        if(time<0)return ""
        return cues.getCues(time).mapNotNull {it.text}.joinToString("\n")
    }
    companion object {
        fun read(input:InputStream):VideoSubtitles {
            val data=ByteArrayOutputStream()
            val buffer=ByteArray(8192)
            input.use {
                while(true){
                    val n=it.read(buffer)
                    if(n<0)break
                    require(data.size()+n<=(16 shl 20)){"Subtitle exceeds size limit"}
                    data.write(buffer,0,n)
                }
            }
            val bytes=data.toByteArray()
            return VideoSubtitles(WebvttParser().parseToLegacySubtitle(bytes,0,bytes.size))
        }
    }
}
