package org.wackybooks.app

import android.util.Xml
import org.xmlpull.v1.XmlPullParser
import java.io.*
import java.net.*
import java.util.UUID
import java.util.concurrent.*

internal object Dlna {
    data class Device(val label:String,val address:InetAddress,val control:URI,val service:String)
    private const val transport="urn:schemas-upnp-org:service:AVTransport:"
    private const val target="urn:schemas-upnp-org:device:MediaRenderer:1"
    private fun request(uri:URI,soap:String?=null,body:String?=null):Map<String,String>{
        val c=uri.toURL().openConnection() as HttpURLConnection
        try {
            c.instanceFollowRedirects=false;c.connectTimeout=1800;c.readTimeout=2500
            if(body!=null){
                c.doOutput=true;c.setRequestProperty("Content-Type","text/xml; charset=utf-8")
                c.setRequestProperty("SOAPAction","\"$soap\"")
                c.outputStream.use {it.write(body.toByteArray())}
            }
            check(c.responseCode in 200..299)
            val data=ByteArrayOutputStream();val buffer=ByteArray(8192)
            c.inputStream.use {input->while(true){val n=input.read(buffer);if(n<0)break;require(data.size()+n<=262144);data.write(buffer,0,n)}}
            val text=data.toString("UTF-8");require(!text.contains("<!DOCTYPE",true))
            if(text.isBlank())return emptyMap()
            val xml=Xml.newPullParser();xml.setInput(StringReader(text));val result=mutableMapOf<String,String>()
            var service="";var url=""
            while(xml.next()!=XmlPullParser.END_DOCUMENT){
                if(xml.eventType==XmlPullParser.START_TAG)when(val name=xml.name){
                    "service"->{service="";url=""}
                    "serviceType"->service=xml.nextText().trim()
                    "controlURL"->url=xml.nextText().trim()
                    "friendlyName","RelTime","TrackDuration","CurrentTransportState","TrackURI"->result[name]=xml.nextText().trim()
                }else if(xml.eventType==XmlPullParser.END_TAG && xml.name=="service" && service in listOf(transport+"1",transport+"2",transport+"3") && url.isNotEmpty()){
                    result["service"]=service;result["url"]=url
                }
            }
            return result
        }finally{c.disconnect()}
    }
    private fun validate(uri:URI,peer:InetAddress):URI {
        require(uri.scheme=="http" && uri.host==peer.hostAddress && uri.rawUserInfo==null && uri.fragment==null && (uri.port==-1||uri.port in 1..65535))
        return uri
    }
    fun describe(peer:InetAddress,location:String):Device {
        val uri=validate(URI(location),peer);val data=request(uri)
        return Device(data["friendlyName"]?.take(80)?:peer.hostAddress.orEmpty(),peer,validate(uri.resolve(data.getValue("url")),peer),data.getValue("service"))
    }
    fun discover():List<Device>{
        val message="M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 2\r\nST: $target\r\n\r\n".toByteArray()
        val locations=linkedMapOf<InetAddress,String>()
        DatagramSocket().use {socket->
            socket.send(DatagramPacket(message,message.size,InetAddress.getByName("239.255.255.250"),1900))
            val end=System.nanoTime()+2600000000L;socket.soTimeout=350
            while(System.nanoTime()<end && locations.size<12){
                val p=DatagramPacket(ByteArray(8192),8192)
                try{socket.receive(p)}catch(_:SocketTimeoutException){continue}
                if(p.address !is Inet4Address || !p.address.isSiteLocalAddress)continue
                val lines=String(p.data,0,p.length).lines()
                if(!lines.first().startsWith("HTTP/1.1 200"))continue
                val location=lines.firstOrNull{it.startsWith("location:",true)}?.substringAfter(':')?.trim()?:continue
                locations[p.address]=location
            }
        }
        val pool=Executors.newFixedThreadPool(4)
        return try {
            pool.invokeAll(locations.map {(peer,url)->Callable {describe(peer,url)}},5,TimeUnit.SECONDS).mapNotNull {runCatching {it.get()}.getOrNull()}
        }finally{pool.shutdownNow()}
    }
    fun action(device:Device,name:String,args:String=""):Map<String,String>{
        val xml="""<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:$name xmlns:u="${device.service}"><InstanceID>0</InstanceID>$args</u:$name></s:Body></s:Envelope>"""
        return request(device.control,device.service+"#"+name,xml)
    }
    fun time(ms:Long)=String.format(java.util.Locale.ROOT,"%02d:%02d:%02d",ms/3600000,ms/60000%60,ms/1000%60)
    fun millis(text:String?):Long? {
        val parts=text?.substringBefore('.')?.split(':')?.map {it.toLongOrNull()?:return null}?:return null
        if(parts.size!=3||parts[0] !in 0L..9999L||parts[1] !in 0L..59L||parts[2] !in 0L..59L)return null
        return ((parts[0]*60+parts[1])*60+parts[2])*1000
    }
}

/** Compatibility output is a new stream whose zero represents a position in the source. */
internal class CastTranscode(start:Long,private val options:Map<String,String> = emptyMap()){
    val offset=start.coerceIn(0,4294967295L*1000)/1000*1000
    fun position(relative:Long)=if(relative>Long.MAX_VALUE-offset)Long.MAX_VALUE else offset+relative.coerceAtLeast(0)
    fun path(id:Long)=buildString {
        append("/api/book/$id/file?compat=1&start="+offset/1000)
        for(name in listOf("tone","audio","bitmap","delay")){
            options[name]?.takeIf {it.isNotBlank()}?.let {append("&$name="+android.net.Uri.encode(it))}
        }
    }
}

/** A selected renderer receives only one short-lived, peer-bound media URL. */
internal class CastRelay(private val peer:InetAddress,private val site:Site,private val id:Long,
                         private val shelf:OfflineShelf?,format:String,private val captions:ByteArray?=null,private val transcode:CastTranscode?=null):Closeable {
    init {require(transcode==null || shelf==null)}
    private val local=DatagramSocket().use{it.connect(peer,1900);it.localAddress}
    private val server=ServerSocket(0,4,local)
    private val path="/"+UUID.randomUUID()+"."+(if(transcode!=null)"mp4" else format).takeIf{it.matches(Regex("[a-z0-9]{2,6}"))}.orEmpty()
    private val address="http://"+local.hostAddress+":"+server.localPort
    val url=address+path
    private val subtitlePath=captions?.let {"$path.srt"}
    val subtitleURL=subtitlePath?.let {address+it}
    private val videoType=if(transcode!=null)"video/mp4" else LocalFormats.mime(format) ?: URLConnection.guessContentTypeFromName(path) ?: "video/mp4"
    fun transportArguments(withSubtitles:Boolean=true):String {
        val subtitle=subtitleURL?.takeIf {withSubtitles}
            ?.let {"""<sec:CaptionInfoEx sec:type="srt">$it</sec:CaptionInfoEx>"""}.orEmpty()
        val meta="""<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns:sec="http://www.sec.co.kr/"><item id="0" parentID="-1" restricted="1"><dc:title>WackyBooks</dc:title><upnp:class>object.item.videoItem</upnp:class><res protocolInfo="http-get:*:$videoType:*">$url</res>$subtitle</item></DIDL-Lite>"""
        return "<CurrentURI>"+android.text.TextUtils.htmlEncode(url)+"</CurrentURI><CurrentURIMetaData>"+
            android.text.TextUtils.htmlEncode(meta)+"</CurrentURIMetaData>"
    }
    private val cookie=if(shelf==null)site.cookie() else null
    private val upstream=ConcurrentHashMap.newKeySet<HttpURLConnection>()
    private val clients=ConcurrentHashMap.newKeySet<Socket>()
    private val pool=Executors.newFixedThreadPool(5)
    init {
        pool.execute {
            while(!server.isClosed){
                val socket=runCatching {server.accept()}.getOrNull()?:break
                if(socket.inetAddress!=peer || clients.size>=4 || server.isClosed){socket.close();continue}
                clients.add(socket)
                runCatching {pool.execute {try{runCatching {socket.use {serve(it)}}}finally{clients.remove(socket)}}}.onFailure {socket.close()}
            }
        }
    }
    private fun serve(socket:Socket){
        socket.soTimeout=5000
        val input=socket.getInputStream().buffered();val header=StringBuilder()
        while(header.length<8192 && !header.endsWith("\r\n\r\n")){
            val n=input.read();if(n<0)return;header.append(n.toChar())
        }
        if(!header.endsWith("\r\n\r\n"))return
        val lines=header.lines();val request=lines.first().split(' ')
        if(request.size!=3 || request[0] !in listOf("HEAD","GET"))return
        val isSubtitle=request[1]==subtitlePath
        if(request[1]!=path && !isSubtitle)return
        val captionRequested=!isSubtitle && lines.any {it.substringBefore(':').equals("GetCaptionInfo.sec",true) &&
            it.substringAfter(':').trim()=="1"}
        val range=lines.firstOrNull{it.startsWith("range:",true)}?.substringAfter(':')?.trim()
        if(range!=null && !range.matches(Regex("bytes=[0-9]{1,18}-[0-9]{0,18}")))return
        val head=request[0]=="HEAD";val out=socket.getOutputStream()
        fun reply(type:String,size:Long,contentRange:String?){
            val status=if(contentRange==null)"200 OK" else "206 Partial Content"
            val headers=buildString {
                append("HTTP/1.1 $status\r\nConnection: close\r\nAccept-Ranges: ${if(transcode!=null && !isSubtitle)"none" else "bytes"}\r\nContent-Type: $type\r\n")
                append("transferMode.dlna.org: Streaming\r\nCache-Control: no-store\r\n")
                if(size>=0)append("Content-Length: $size\r\n")
                if(contentRange!=null)append("Content-Range: $contentRange\r\n")
                if(captionRequested && subtitleURL!=null)append("CaptionInfo.sec: $subtitleURL\r\n")
                append("\r\n")
            }
            out.write(headers.toByteArray());out.flush()
        }
        if(isSubtitle){
            val bytes=requireNotNull(captions)
            val total=bytes.size.toLong()
            val start=range?.substringAfter('=')?.substringBefore('-')?.toLong() ?:0
            val end=minOf(range?.substringAfter('-')?.toLongOrNull() ?: total-1,total-1)
            require(start in 0..end)
            val size=end-start+1
            reply("application/x-subrip",size,if(range==null)null else "bytes $start-$end/$total")
            if(!head)out.write(bytes,start.toInt(),size.toInt())
        }else if(shelf!=null){
            val key="book-$id";val total=shelf.size(key)
            val start=range?.substringAfter('=')?.substringBefore('-')?.toLong()?:0L
            val end=minOf(range?.substringAfter('-')?.toLongOrNull()?:total-1,total-1)
            require(start in 0..end)
            val size=end-start+1
            reply(videoType,size,if(range==null)null else "bytes $start-$end/$total")
            if(!head)shelf.open(key,start).use {src->
                var left=size;val buf=ByteArray(65536)
                while(left>0 && !server.isClosed){val n=src.read(buf,0,minOf(left,buf.size.toLong()).toInt());if(n<0)break;out.write(buf,0,n);left-=n}
            }
        }else{
            require(cookie!=null && cookie==site.cookie())
            if(transcode!=null && range!=null && range.substringAfter('=').substringBefore('-').toLong()!=0L){
                out.write("HTTP/1.1 416 Range Not Satisfiable\r\nConnection: close\r\nAccept-Ranges: none\r\nContent-Length: 0\r\n\r\n".toByteArray())
                return
            }
            val c=site.connect(transcode?.path(id) ?: "/api/book/$id/file",cookie)
            upstream.add(c)
            try{
                if(server.isClosed)return
                c.requestMethod=request[0];c.setRequestProperty("Accept-Encoding","identity")
                if(transcode==null && range!=null)c.setRequestProperty("Range",range)
                val status=c.responseCode
                if(status !in listOf(200,206)){
                    out.write("HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\nContent-Length: 0\r\n\r\n".toByteArray())
                    return
                }
                if(transcode!=null)check(status==200 && c.contentType?.substringBefore(';')=="video/mp4")
                reply(c.contentType?:videoType,c.contentLengthLong,c.getHeaderField("Content-Range"))
                if(!head)c.inputStream.use {it.copyTo(out,65536)}
            }finally{upstream.remove(c);c.disconnect()}
        }
    }
    override fun close(){
        server.close();clients.forEach{runCatching{it.close()}}
        upstream.forEach{connection->
            // Disconnect can wait on a blocking read. Keep the UI responsive.
            Thread {runCatching {connection.disconnect()}}.apply {isDaemon=true;start()}
        }
        pool.shutdownNow()
    }
}
