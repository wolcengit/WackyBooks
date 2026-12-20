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
    fun srt(delayMs:Long):ByteArray? {
        fun timestamp(millis:Long)=String.format(java.util.Locale.ROOT,"%02d:%02d:%02d,%03d",
            millis/3600000,millis/60000%60,millis/1000%60,millis%1000)
        val out=StringBuilder()
        var count=0
        for(index in 0 until cues.eventTimeCount-1){
            val at=cues.getEventTime(index)
            val begin=(at/1000+delayMs).coerceAtLeast(0)
            val end=cues.getEventTime(index+1)/1000+delayMs
            if(end<=begin)continue
            val text=cues.getCues(at).mapNotNull {it.text}.joinToString("\n")
                .lineSequence().map(String::trim).filter(String::isNotBlank).joinToString("\r\n")
            if(text.isBlank())continue
            out.append(++count).append("\r\n").append(timestamp(begin)).append(" --> ")
                .append(timestamp(end)).append("\r\n").append(text).append("\r\n\r\n")
            if(out.length>16*1024*1024)return null
        }
        return out.toString().toByteArray(Charsets.UTF_8).takeIf {it.isNotEmpty() && it.size<=16*1024*1024}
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
