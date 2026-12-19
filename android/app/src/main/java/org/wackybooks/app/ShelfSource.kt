package org.wackybooks.app

import android.net.Uri
import androidx.media3.datasource.BaseDataSource
import androidx.media3.datasource.DataSpec
import androidx.media3.datasource.DataSource
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import java.io.IOException
import java.io.InputStream

/** Range reads for encrypted media. External subtitle files use Media3's regular file reader. */
@androidx.media3.common.util.UnstableApi
internal class ShelfSource(private val shelf:OfflineShelf,private val key:String):BaseDataSource(false) {
    private var input:InputStream?=null
    private var uri:Uri?=null
    private var remaining=0L
    override fun getUri()=uri
    override fun open(spec:DataSpec):Long {
        transferInitializing(spec)
        try {
            uri=spec.uri
            val file=requireNotNull(shelf.file(key))
            if(spec.uri==Uri.fromFile(file)) {
                remaining=shelf.size(key)-spec.position
                require(remaining>=0);input=shelf.open(key,spec.position)
            } else {
                val chosen=(listOf(shelf.subtitle(key))+(0..11).map{shelf.subtitle(key,it)}).first{Uri.fromFile(it)==spec.uri}
                remaining=chosen.length()-spec.position;require(remaining>=0)
                input=chosen.inputStream().apply {channel.position(spec.position)}
            }
            if(spec.length>=0)remaining=minOf(remaining,spec.length)
            transferStarted(spec);return remaining
        } catch(e:Exception){throw IOException("离线媒体无法打开",e)}
    }
    override fun read(buffer:ByteArray,offset:Int,length:Int):Int {
        if(length==0)return 0
        if(remaining==0L)return -1
        val n=requireNotNull(input).read(buffer,offset,minOf(remaining,length.toLong()).toInt())
        if(n>0){remaining-=n;bytesTransferred(n)}
        return n
    }
    override fun close(){try{input?.close()}finally{if(input!=null)transferEnded();input=null;uri=null}}
    companion object {
        fun factory(shelf:OfflineShelf,key:String)=DefaultMediaSourceFactory(DataSource.Factory {ShelfSource(shelf,key)})
    }
}
