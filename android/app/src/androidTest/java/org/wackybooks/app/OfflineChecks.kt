package org.wackybooks.app

import android.app.Activity
import android.app.Instrumentation
import android.content.Intent
import android.os.Bundle
import android.webkit.CookieManager
import org.json.JSONArray
import org.json.JSONObject
import java.net.InetAddress
import java.net.ServerSocket
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import kotlin.concurrent.thread

/** Self-contained instrumentation smoke test. No real server or account required. */
class OfflineChecks:Instrumentation() {
    @Volatile private var webRuntime:WebRuntime?=null
    private var movedVolumes=false
    private var testDirectory=false
    private var testNarration=false
    override fun newActivity(cl:ClassLoader,className:String,intent:Intent):Activity =
        super.newActivity(cl,className,intent).also { activity ->
            if(activity is MainActivity)webRuntime?.let {runtime->activity.detectWebRuntime={runtime}}
        }

    override fun onCreate(arguments:Bundle?) {super.onCreate(arguments);testDirectory=arguments?.getString("directoryFixture")=="true";testNarration=arguments?.getString("narrationFixture")=="true";start()}
    override fun onStart() {
        val result=runCatching { exercise() }
        val report=Bundle().apply { putString("stream",result.exceptionOrNull()?.stackTraceToString() ?: "PASS DLNA control, range relay, transcode relay and subtitle timeline, encrypted resumable staging, shelf records, range reads and attachments, tamper rejection, offline files, storage selection (${if(movedVolumes)"tested migration between volumes" else "one mounted volume"})${if(testDirectory)" and system directory grant/recovery" else ""}, authenticated document backup and legacy restore, local file association, CHM outlines, comic and Office downloads, and chunk checkpoints, range resume, content version and late replacement, reader isolation, paused video seek, completed replay, HDR download parameters, downloaded text subtitles, subtitle timing and style, and offline decode fallback, isolated legacy site switching, restored OIDC callback, scoped HTTPS book links, WebView compatibility paths, scheduled album subscriptions${if(testNarration)", background TTS with media controls and resume" else ""}, widget track controls, fixed online audio queue, playback recovery with ticket renewal and audio upload after reconnect") }
        finish(if(result.isSuccess) Activity.RESULT_OK else Activity.RESULT_CANCELED,report)
    }
    @androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)
    private fun exercise() {
        val reader="a".repeat(32)
        val bytes=ByteArray(400000){(it%199).toByte()}
        val server=ServerSocket(0,8,InetAddress.getByName("127.0.0.73"))
        val site=Site("http://127.0.0.73:"+server.localPort)
        val shelf=OfflineShelf(targetContext,site,reader)
        val other=OfflineShelf(targetContext,site,"b".repeat(32))
        var resumed=false
        val castRequests=java.util.concurrent.CopyOnWriteArrayList<String>()
        val corruptRange=java.util.concurrent.atomic.AtomicBoolean(false)
        val oidcAccepted=CountDownLatch(1)
        val verifier="11111111-1111-1111-1111-11111111111122222222-2222-2222-2222-222222222222"
        val rejectedRange=java.util.concurrent.atomic.AtomicBoolean(false)
        val attachmentRequests=java.util.concurrent.ConcurrentHashMap<String,Int>()
        val strongRanges=java.util.concurrent.CopyOnWriteArrayList<String>()
        val requests=java.util.concurrent.CopyOnWriteArrayList<Int>()
        val audioSynced = CountDownLatch(1)
        val snapshotStarted = CountDownLatch(1)
        val snapshotAdvanced = CountDownLatch(1)
        val snapshotReturned = CountDownLatch(1)
        val temporaryTicketFailure=java.util.concurrent.atomic.AtomicBoolean(false)
        val rejectedAudioTicket=java.util.concurrent.atomic.AtomicBoolean(false)
        val recoveredAt=java.util.concurrent.CopyOnWriteArrayList<String>()
        val fileVersion=java.util.concurrent.atomic.AtomicReference("v1")
        val officeAvailable=java.util.concurrent.atomic.AtomicBoolean(true)
        val albumAuthorized=java.util.concurrent.atomic.AtomicBoolean(false)
        val albumTracks=java.util.concurrent.atomic.AtomicInteger(1)
        val albumRequests=java.util.concurrent.atomic.AtomicInteger(0)
        val video=context.assets.open("resume.webm").use { it.readBytes() }
        val convertedVideo=ByteArray(200000){video[it%video.size]}
        val samples = ByteArray(20 * 8000 * 2)
        val wave = ByteBuffer.allocate(44 + samples.size).order(ByteOrder.LITTLE_ENDIAN)
            .put("RIFF".toByteArray()).putInt(36 + samples.size).put("WAVEfmt ".toByteArray())
            .putInt(16).putShort(1).putShort(1).putInt(8000).putInt(16000)
            .putShort(2).putShort(16).put("data".toByteArray()).putInt(samples.size).put(samples).array()
        val comic=java.io.ByteArrayOutputStream().also { buffer ->
            java.util.zip.ZipOutputStream(buffer).use { zip->
                zip.putNextEntry(java.util.zip.ZipEntry("00001.png"))
                zip.write("preview page".toByteArray());zip.closeEntry()
            }
        }.toByteArray()
        val responder=thread(isDaemon=true) {
            while(!server.isClosed) {
                val socket=runCatching {server.accept()}.getOrNull() ?: break
                runCatching {socket.use {
                    val input=it.getInputStream().buffered()
                    fun line()=generateSequence { input.read().takeIf { b->b>=0 && b!=10 } }
                        .map { b->b.toChar() }.joinToString("").trimEnd('\r')
                    val request=line().split(' ')
                    val wireURL=request[1]
                    val url=wireURL.removeSuffix("&offline=1").removeSuffix("?offline=1")
                    val headers=generateSequence {line()}.takeWhile {h->h.isNotEmpty()}.toList()
                    val range=headers.firstOrNull {h->h.startsWith("Range:",true)}?.substringAfter("bytes=")?.substringBefore('-')?.toInt() ?: 0
                    val attachment=url.substringBefore('?').takeIf {it.startsWith("/api/book/10/")}
                    val attempts=attachment?.let {attachmentRequests.merge(it,1,Int::plus)}
                    val preparing=attachment=="/api/book/10/file" && attempts==1
                    val tag=when(attachment){
                        "/api/book/10/file" -> "\"video-fixture\""
                        "/api/book/10/subtitle" -> "\"subtitle-fixture\""
                        else -> null
                    }
                    if(range>0 && tag!=null){
                        check(headers.any {h->h.equals("If-Range: $tag",true)})
                        strongRanges.add(attachment)
                    }
                    val temporaryFailure=url=="/api/audio/ticket" && temporaryTicketFailure.get()
                    val rejectTicket=url.startsWith("/api/audio/file?id=20&") && rejectedAudioTicket.compareAndSet(false,true)
                    val payload=when {
                        temporaryFailure||rejectTicket -> byteArrayOf()
                        url=="/device.xml"->"""<root><device><friendlyName>TV</friendlyName><service><serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType><controlURL>/control</controlURL></service></device></root>""".toByteArray()
                        url=="/control"->"""<root><RelTime>00:12:34</RelTime></root>""".toByteArray()
                        url=="/"->"""<!doctype html><script>
                            WackyBooksHost.onmessage=async event=>{
                              const msg=JSON.parse(event.data);
                              if(msg.type!=='redeem')return;
                              const response=await fetch('/api/oidc/redeem',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({Verifier:msg.verifier,Code:msg.code})});
                              WackyBooksHost.postMessage(JSON.stringify({type:'oidcResult',challenge:msg.challenge,ok:response.ok}));
                            };
                            WackyBooksHost.postMessage(JSON.stringify({type:'ready'}));
                        </script>""".toByteArray()
                        url=="/api/session"->"""{"readerKey":"$reader","offlineOffice":${officeAvailable.get()},"authenticated":${albumAuthorized.get()},"setup":false,"mobileOIDC":true}""".toByteArray()
                        url=="/api/oidc/redeem"-> {
                            val size=headers.first{it.startsWith("Content-Length:",true)}.substringAfter(':').trim().toInt()
                            val body=JSONObject(ByteArray(size){input.read().toByte()}.decodeToString())
                            check(body.getString("Verifier")==verifier && body.getString("Code")=="A1B2C3D4")
                            oidcAccepted.countDown()
                            "true".toByteArray()
                        }
                        url=="/api/audio/ticket" -> {
                            check(headers.any { h -> h.equals("Cookie: wacky_session=renewed", true) })
                            """{"readerKey":"$reader","token":"fixture-ticket"}""".toByteArray()
                        }
                        url.startsWith("/api/audio/progress") -> {
                            check(headers.any { h -> h.equals("Authorization: Bearer fixture-ticket", true) })
                            val size=headers.first { h->h.startsWith("Content-Length:", true) }.substringAfter(':').trim().toInt()
                            val body=JSONObject(ByteArray(size) { input.read().toByte() }.decodeToString())
                            check(body.getString("ReaderKey")==reader && body.getDouble("Position")>0)
                            audioSynced.countDown()
                            body.put("Revision",2).toString().toByteArray()
                        }
                        url.startsWith("/api/audio?kind=music&view=tracks&album=") -> {
                            val parsed=android.net.Uri.parse(site.origin+url)
                            check(parsed.getQueryParameter("album")=="New & old" && parsed.getQueryParameter("library")=="1")
                            albumRequests.incrementAndGet()
                            val items=JSONArray()
                            val total=albumTracks.get()
                            repeat(total){i->items.put(JSONObject().put("ID",40+i).put("Format","wav").put("Title","Song "+i))}
                            JSONObject().put("items",items).put("total",total).toString().toByteArray()
                        }
                        url=="/api/audio?kind=music&view=tracks&ids=17,18" -> {
                            check(headers.any { h -> h.equals("Authorization: Bearer fixture-ticket", true) })
                            """{"items":[null,{"ID":18,"Kind":"music","Title":"Snapshot next","Format":"wav","Seconds":20}]}""".toByteArray()
                        }
                        url=="/api/audio?kind=music&view=tracks&ids=17,19" -> {
                            check(headers.any { h -> h.equals("Authorization: Bearer fixture-ticket", true) })
                            """{"items":[null,{"ID":19,"Kind":"music","Title":"Snapshot start","Format":"wav","Seconds":20}]}""".toByteArray()
                        }
                        url.startsWith("/api/audio/file") -> {
                            if(url.contains("id=19")){
                                if(snapshotAdvanced.count==0L)snapshotReturned.countDown() else snapshotStarted.countDown()
                            }
                            if(url.contains("id=18"))snapshotAdvanced.countDown()
                            if(url.startsWith("/api/audio/file?id=20&")||url.startsWith("/api/audio/file?id=21&"))recoveredAt.add(url)
                            wave.copyOfRange(range,wave.size)
                        }
                        url=="/api/progress?kind=book&id=1"->"""{"Revision":4,"Position":0,"ContentVersion":"${fileVersion.get()}"}""".toByteArray()
                        url.startsWith("/api/progress")->"""{"Revision":1,"Position":0,"ContentVersion":"v1"}""".toByteArray()
                        url.startsWith("/api/book/2/file")-> {
                            val part=url.substringAfterLast('=').toInt();requests.add(part);"part-$part".toByteArray()
                        }
                        url=="/api/book/11/manifest?outline=1"->"""{"titles":["A","B"],"outline":[{"title":"Part","children":[{"title":"B","index":1,"fragment":"inside"}]}]}""".toByteArray()
                        url=="/api/book/12/manifest?outline=1"->"""["A","B"]""".toByteArray()
                        url.startsWith("/api/book/11/chapter?index=")||url.startsWith("/api/book/12/chapter?index=")->""""<p data-anchor='inside'>Chapter ${url.last()}</p><img src='/api/book/11/resource?index=5'>"""".toByteArray()
                        url=="/api/book/11/resource?index=5"->"chm image contents".toByteArray()
                        url=="/api/book/22/file"->video
                        url=="/api/book/22/subtitle?track=first&shiftMs=500"->"WEBVTT\n\n00:00:01.500 --> 00:00:04.500\nSelected text\n".toByteArray()
                        url=="/api/book/22/subtitle?track=second"->"WEBVTT\n\n00:00:01.000 --> 00:00:04.000\nAlternate text\n".toByteArray()
                        url=="/api/book/20/download" || url=="/api/book/20/file?preview=1&page=0"->"portable".toByteArray()
                        url=="/api/book/21/download"->"badcopy!".toByteArray()
                        url=="/api/book/15/file?office=pdf"->"%PDF-1.7 fixture".toByteArray()
                        url=="/api/book/13/file?comic=cbz"->comic.copyOfRange(range,comic.size)
                        url.startsWith("/api/book/9/file?compat=1") -> {
                            check(headers.none {h->h.startsWith("Range:",true)})
                            check(headers.any {h->h.equals("Cookie: wacky_session=offline-test",true)})
                            castRequests.add(request[0]+" "+url)
                            convertedVideo
                        }
                        url=="/api/book/9/file"->video.copyOfRange(range,video.size)
                        url=="/api/book/9/subtitle?track=fixture&shiftMs=0"->"WEBVTT\n\n00:00:01.000 --> 00:00:03.000\nSubtitle fixture\n\n".toByteArray()
                        attachment=="/api/book/10/file"->{
                            check(url.contains("tone=PQ"));if(preparing)ByteArray(0) else convertedVideo.copyOfRange(range,convertedVideo.size)
                        }
                        attachment=="/api/book/10/cover"->"cover fixture".toByteArray()
                        attachment=="/api/book/10/subtitle"->if(attempts==1)"WEB".toByteArray() else "WEBVTT\n".toByteArray().let { data->data.copyOfRange(range,data.size) }
                        url.contains("/file")->bytes.copyOfRange(range,bytes.size)
                        else->ByteArray(0)
                    }
                    val total=when {
                        url=="/api/book/9/file" -> video.size
                        url.startsWith("/api/audio/file") -> wave.size
                        attachment=="/api/book/10/file" -> convertedVideo.size
                        attachment=="/api/book/10/subtitle" -> 7
                        else -> bytes.size
                    }
                    val status=if(temporaryFailure)"503 Service Unavailable" else if(rejectTicket)"401 Unauthorized" else if(range>0) {
                        resumed=true
                        val end=if(corruptRange.compareAndSet(true,false)){rejectedRange.set(true);total-2}else total-1
                        "206 Partial Content\r\nContent-Range: bytes $range-$end/$total"
                    } else if(preparing) "202 Accepted" else "200 OK"
                    val pages=if(url.startsWith("/api/book/2/file"))"X-Text-Pages: 4\r\n" else ""
                    val length=if(attachment=="/api/book/10/subtitle" && attempts==1)7 else payload.size
                    val comicHeader=if(url=="/api/book/13/file?comic=cbz")"Content-Type: application/vnd.comicbook+zip\r\n" else ""
                    val officeHeader=if(url=="/api/book/15/file?office=pdf")"Content-Type: application/pdf\r\n" else ""
                    val transferHeaders=(if(url.startsWith("/api/book/9/file?compat=1"))"Content-Type: video/mp4\r\n" else "")+(if(url=="/")"Content-Type: text/html; charset=utf-8\r\n" else "")+officeHeader+comicHeader+(if(preparing)"X-Wacky-Preparing: 1\r\nRetry-After: 1\r\n" else "")+
                        (tag?.let {"ETag: $it\r\n"} ?: "")
                    val out=it.getOutputStream();out.write("HTTP/1.1 $status\r\nConnection: close\r\n${pages}${transferHeaders}Content-Length: $length\r\n\r\n".toByteArray());out.write(payload);out.flush()
                }}
            }
        }
        try {
            runOnMainSync { CookieManager.getInstance().setCookie(site.origin,"wacky_session=offline-test; Path=/") }
            val peer=InetAddress.getByName("127.0.0.73")
            val tv=Dlna.describe(peer,site.origin+"/device.xml")
            check(tv.label=="TV" && Dlna.millis(Dlna.action(tv,"GetPositionInfo")["RelTime"])==754000L)
            check(runCatching {Dlna.describe(peer,"http://127.0.0.1/device.xml")}.isFailure)
            val item=JSONObject("""{"kind":"book","id":1,"format":"pdf","title":"test"}""")
            check(runCatching {shelf.download(item){n,_->if(n>=65536)error("paused")}}.isFailure)
            check(shelf.partial("book-1").length()>0 && shelf.list().length()==0)
            shelf.download(item){_,_->}
            check(resumed && shelf.file("book-1")!!.readBytes().contentEquals(bytes))
            check(shelf.verify("book-1")=="ok")
            shelf.remove("book-1")
            check(runCatching {shelf.download(item){n,_->if(n>=65536)error("paused")}}.isFailure)
            corruptRange.set(true)
            shelf.download(item){_,_->}
            check(rejectedRange.get() && shelf.open("book-1").use {it.readBytes()}.contentEquals(bytes))
            val plain=requireNotNull(shelf.file("book-1"))
            java.io.RandomAccessFile(plain,"rw").use { it.write(17) }
            check(shelf.verify("book-1")=="damaged")
            check(runCatching {shelf.encryptExisting("book-1"){true}}.isFailure)
            java.io.RandomAccessFile(plain,"rw").use { it.write(0) }
            check(other.list().length()==0 && other.file("book-1")==null)
            shelf.update("book-1",JSONObject("""{"Revision":5,"Position":8,"ContentVersion":"v1"}"""))
            shelf.update("book-1",JSONObject("""{"Revision":1,"Position":3,"ContentVersion":"v1"}"""))
            check(shelf.entry("book-1")!!.getJSONObject("record").getInt("Position")==8)
            shelf.update("book-1",JSONObject("""{"Revision":3,"Position":1,"ContentVersion":"v2"}"""))
            check(shelf.entry("book-1")!!.getBoolean("outdated"))
            check(runCatching {shelf.download(item){n,_->if(n>=65536)error("paused")}}.isFailure)
            check(shelf.file("book-1")!!.readBytes().contentEquals(bytes))
            check(runCatching {shelf.encryptExisting("book-1"){false}}.isFailure)
            check(shelf.file("book-1")==plain)
            shelf.encryptExisting("book-1"){true}
            check(!plain.exists() && shelf.verify("book-1")=="ok")
            check(shelf.open("book-1").use{it.readBytes()}.contentEquals(bytes))
            check(shelf.entry("book-1")!!.getJSONObject("record").getInt("Position")==8)
            val metadata=java.io.File(plain.parentFile,"book-1.json")
            check(metadata.readBytes().first()==0.toByte() && !metadata.readText().contains("ContentVersion"))
            val encoded=metadata.readBytes()
            metadata.writeBytes(encoded.clone().also {it[it.lastIndex]=(it.last().toInt() xor 1).toByte()})
            check(shelf.entry("book-1")==null)
            metadata.writeBytes(encoded)
            fileVersion.set("v2")
            resumed=false
            check(runCatching {shelf.download(item){n,_->if(n>=65536)error("paused")}}.isFailure)
            val scratch=java.io.File(metadata.parentFile,"book-1.partial.vault")
            check(scratch.length()>65536 && !shelf.partial("book-1").exists())
            check(!scratch.readBytes().copyOfRange(4,128).contentEquals(bytes.copyOfRange(0,124)))
            // A process may stop during a new frame write. Only its complete predecessors survive.
            scratch.appendBytes(byteArrayOf(0,0,0,32,1,2))
            shelf.download(item){_,_->}
            check(resumed && !scratch.exists() && shelf.verify("book-1")=="ok")
            fileVersion.set("v3")
            val active=requireNotNull(shelf.file("book-1"))
            var complete=0
            val failed=runCatching {shelf.download(item){n,total->if(n==total && total>0 && ++complete==2)fileVersion.set("v4")}}
            check(failed.exceptionOrNull()?.message=="下载期间源文件已变更，请重新下载")
            check(shelf.file("book-1")==active && shelf.open("book-1").use{it.readBytes()}.contentEquals(bytes))
            check(shelf.entry("book-1")!!.getJSONObject("record").getString("ContentVersion")=="v2")
            shelf.download(item){_,_->}
            check(shelf.entry("book-1")!!.getJSONObject("record").getString("ContentVersion")=="v4")
            for(id in listOf(11,12)) {
                val chm=JSONObject("""{"kind":"book","id":$id,"format":"chm","title":"Contents"}""")
                val key="book-$id"
                shelf.download(chm){_,_->}
                val entry=requireNotNull(shelf.entry(key))
                check(entry.getJSONArray("titles").length()==2 && entry.getJSONArray("offsets").length()==3)
                val nested=entry.optJSONArray("outline")?.getJSONObject(0)?.getJSONArray("children")?.getJSONObject(0)
                if(id==11){
                    check(nested?.getInt("index")==1 && nested.getString("fragment")=="inside")
                    check(shelf.openAttachment(key,"image-5")?.use {it.readBytes().decodeToString()}=="chm image contents")
                    shelf.encryptExisting(key){true}
                    check(shelf.verify(key)=="ok")
                    check(shelf.openAttachment(key,"image-5")?.use {it.readBytes().decodeToString()}=="chm image contents")
                    check(!java.io.File(requireNotNull(shelf.file(key)).parentFile,"$key.images").exists())
                } else check(nested==null)
                shelf.remove(key)
            }
            val cbr=JSONObject("""{"kind":"book","id":13,"format":"cbr","title":"Converted comic"}""")
            shelf.download(cbr){_,_->}
            val cachedComic=requireNotNull(shelf.entry("book-13"))
            check(cachedComic.getString("format")=="cbz" && shelf.request(cachedComic)?.getString("format")=="cbr")
            check(shelf.open("book-13").use{it.readBytes()}.contentEquals(comic))
            shelf.remove("book-13")
            val unsupported=JSONObject("""{"kind":"book","id":14,"format":"cb7","title":"Old service"}""")
            check(runCatching{shelf.download(unsupported){_,_->}}.isFailure && shelf.entry("book-14")==null)
            val oldOffice=JSONObject("""{"kind":"book","id":15,"format":"doc","title":"Office download"}""")
            shelf.download(oldOffice){_,_->}
            val pdf=requireNotNull(shelf.entry("book-15"))
            check(pdf.getString("format")=="pdf" && shelf.request(pdf)?.getString("format")=="doc")
            check(shelf.open("book-15").use{it.readBytes()}.decodeToString().startsWith("%PDF-"))
            shelf.remove("book-15")
            officeAvailable.set(false)
            check(runCatching{shelf.download(oldOffice){_,_->}}.isFailure && shelf.entry("book-15")==null)
            val modernOffice=JSONObject("""{"kind":"book","id":16,"format":"docx","title":"Text preview"}""")
            shelf.download(modernOffice){_,_->}
            check(shelf.entry("book-16")?.getString("format")=="docx")
            shelf.remove("book-16")
            officeAvailable.set(true)
            val subtitles=JSONObject("""{"kind":"book","id":22,"format":"webm","title":"Text subtitles","video":true,
                "subtitle":"first","delay":0.5,"subtitles":[{"id":"first","label":"Default language"},{"id":"second","label":"Alternate language"}]}""")
            shelf.download(subtitles){_,_->}
            val meta=requireNotNull(shelf.entry("book-22"))
            check(meta.getString("subtitleLabel")=="Default language" && meta.getLong("subtitleOffsetMs")==500L)
            check(meta.getJSONArray("subtitles").getJSONObject(0).getString("label")=="Alternate language")
            val selected=VideoSubtitles.read(shelf.subtitle("book-22").inputStream())
            val alternate=VideoSubtitles.read(shelf.subtitle("book-22",1).inputStream())
            check(selected.text(1200,0).isEmpty() && selected.text(1800,0)=="Selected text" && alternate.text(1200,0)=="Alternate text")
            check(shelf.verify("book-22")=="ok")
            val oldSubtitle=shelf.subtitle("book-22")
            oldSubtitle.writeText("corrupt subtitle")
            check(runCatching {shelf.encryptExisting("book-22"){true}}.isFailure)
            check(oldSubtitle.isFile && shelf.entry("book-22")?.has("vault")==false)
            shelf.download(subtitles){_,_->}
            shelf.encryptExisting("book-22"){true}
            check(!oldSubtitle.exists() && shelf.verify("book-22")=="ok")
            check(VideoSubtitles.read(requireNotNull(shelf.openAttachment("book-22","subtitle"))).text(1800,0)=="Selected text")
            check(VideoSubtitles.read(requireNotNull(shelf.openAttachment("book-22","sub-1"))).text(1200,0)=="Alternate text")
            val vaultId=shelf.entry("book-22")!!.getString("attachmentVault")
            val vault=java.io.File(oldSubtitle.parentFile,"book-22.attach-$vaultId")
            val stored=java.io.File(vault,"subtitle")
            check(!stored.readBytes().decodeToString().contains("Selected text"))
            java.io.RandomAccessFile(stored,"rw").use {f->val b=f.read();f.seek(0);f.write(b xor 1)}
            check(shelf.verify("book-22")=="damaged")
            shelf.download(subtitles){_,_->} // Existing encrypted files remain encrypted after an update.
            check(!vault.exists() && !oldSubtitle.exists() && shelf.verify("book-22")=="ok")
            shelf.remove("book-22")
            check(oldSubtitle.parentFile!!.listFiles().orEmpty().none {it.name.startsWith("book-22.attach-")})
            val converted=JSONObject("""{"kind":"book","id":10,"format":"webm","title":"Conversion","convert":true,"subtitle":"s1","tone":"PQ"}""")
            check(runCatching {shelf.download(converted){n,total->if(n in 1 until total)error("paused")}}.isFailure)
            check(shelf.partial("book-10").length() in 1 until convertedVideo.size.toLong())
            check(runCatching {shelf.download(converted){_,_->}}.isFailure && shelf.file("book-10")==null)
            shelf.download(converted){_,_->}
            check(attachmentRequests==mapOf("/api/book/10/file" to 3,"/api/book/10/cover" to 1,"/api/book/10/subtitle" to 2)) {attachmentRequests.toString()}
            check(strongRanges==listOf("/api/book/10/file","/api/book/10/subtitle")) {strongRanges.toString()}
            check(shelf.subtitle("book-10").readText()=="WEBVTT\n")
            check(shelf.entry("book-10")?.getString("sdrFrom")=="PQ")
            check(shelf.open("book-10").use {it.readBytes()}.contentEquals(convertedVideo))
            check(shelf.verify("book-10")=="ok")
            shelf.subtitle("book-10").writeText("WEBVXX\n")
            check(shelf.verify("book-10")=="damaged")
            check(shelf.file("book-10")!!.delete())
            check(shelf.verify("book-10")=="missing")
            val missing=shelf.list(includeMissing=true)
            check((0 until missing.length()).any {missing.getJSONObject(it).optString("integrity")=="missing"})
            shelf.download(requireNotNull(shelf.request(requireNotNull(shelf.savedEntry("book-10"))))){_,_->}
            check(shelf.verify("book-10")=="ok")
            shelf.remove("book-10")
            fileVersion.set("v1")
            val saved=shelf.entry("book-1")!!.getLong("saved")
            val scan=shelf.list();val usage=shelf.storageUsage(scan)
            check(usage.getLong("used")==shelf.bytes() && scan.getJSONObject(0).getLong("storageBytes")>=bytes.size)
            check(!DownloadService.cleanCopy(targetContext,shelf,"book-1",saved-1){false})
            check(!DownloadService.cleanCopy(targetContext,shelf,"book-1",saved){true})
            DownloadService.exclusive(shelf,"book-1"){
                check(!DownloadService.cleanCopy(targetContext,shelf,"book-1",saved){false})
            }
            check(DownloadService.cleanCopy(targetContext,shelf,"book-1",saved){false})
            check(shelf.list().length()==0 && shelf.bytes()<usage.getLong("used"))
            val roots=shelf.destinations()
            if(roots.length()>1)shelf.selectVolume(roots.getJSONObject(1).getString("id"))
            shelf.encrypted=true
            shelf.download(item){_,_->}
            val starting=requireNotNull(shelf.file("book-1"))
            val savedCopy=shelf.entry("book-1")!!.getLong("saved")
            check(shelf.relocate("book-1","unmounted",savedCopy){true}=="unavailable")
            if(roots.length()>1) {
                val external=roots.getJSONObject(1).getString("id")
                check(shelf.relocate("book-1","internal",savedCopy-1){true}=="busy")
                var activeChecks=0
                check(runCatching {shelf.relocate("book-1","internal",savedCopy){++activeChecks<3}}.isFailure)
                check(shelf.file("book-1")==starting && starting.isFile)
                check(shelf.relocate("book-1","internal",savedCopy){true}=="moved")
                check(shelf.file("book-1")!=starting && !starting.exists())
                check(shelf.verify("book-1")=="ok")
                check(shelf.relocate("book-1",external,savedCopy){true}=="moved")
                check(shelf.file("book-1")==starting && shelf.verify("book-1")=="ok")
                movedVolumes=true
            }
            if(testDirectory)checkDirectory(shelf,item,bytes){resumed=false;{resumed}}
            val encrypted=requireNotNull(shelf.file("book-1"))
            check(!encrypted.readBytes().contentEquals(bytes))
            check(shelf.open("book-1",260000).use {it.readBytes()}.contentEquals(bytes.copyOfRange(260000,bytes.size)))
            val captions=VideoSubtitles.read("WEBVTT\n\n00:00:01.000 --> 00:00:03.000\nSubtitle fixture\n".byteInputStream()).srt(500)
            check(requireNotNull(captions).decodeToString()=="1\r\n00:00:01,500 --> 00:00:03,500\r\nSubtitle fixture\r\n\r\n")
            CastRelay(InetAddress.getByName("127.0.0.1"),site,1,shelf,"mp4",captions).use {relay->
                val subtitle=requireNotNull(relay.subtitleURL)
                check(relay.transportArguments().contains("&lt;sec:CaptionInfoEx") && relay.transportArguments().contains(subtitle))
                check(!relay.transportArguments(false).contains(subtitle))
                val head=java.net.URL(relay.url).openConnection() as java.net.HttpURLConnection
                try {
                    head.requestMethod="HEAD"
                    head.setRequestProperty("GetCaptionInfo.sec","1")
                    check(head.responseCode==200 && head.getHeaderField("CaptionInfo.sec")==subtitle)
                } finally {head.disconnect()}
                val text=java.net.URL(subtitle).openConnection() as java.net.HttpURLConnection
                try {
                    check(text.responseCode==200 && text.contentType=="application/x-subrip")
                    check(text.inputStream.use {it.readBytes()}.contentEquals(captions))
                } finally {text.disconnect()}

                val c=java.net.URL(relay.url).openConnection() as java.net.HttpURLConnection
                try{
                    c.setRequestProperty("Range","bytes=260000-269999")
                    check(c.responseCode==206 && c.contentLengthLong==10000L)
                    check(c.inputStream.use {it.readBytes()}.contentEquals(bytes.copyOfRange(260000,270000)))
                }finally{c.disconnect()}
            }
            val transcode=CastTranscode(2700,mapOf("audio" to "1","tone" to "PQ"))
            check(transcode.offset==2000L && transcode.position(3500)==5500L)
            val timed=VideoSubtitles.read("WEBVTT\n\n00:00:03.000 --> 00:00:04.000\nClip caption\n".byteInputStream())
            val shifted=requireNotNull(timed.srt(250-transcode.offset))
            check(shifted.decodeToString().contains("00:00:01,250 --> 00:00:02,250"))
            CastRelay(InetAddress.getByName("127.0.0.1"),site,9,null,"webm",shifted,transcode).use {relay->
                val expected="/api/book/9/file?compat=1&start=2&tone=PQ&audio=1"
                fun request(method:String,range:String?,checkResponse:(java.net.HttpURLConnection)->Unit){
                    val connection=java.net.URL(relay.url).openConnection() as java.net.HttpURLConnection
                    try {
                        connection.requestMethod=method
                        connection.readTimeout=5000
                        if(range!=null)connection.setRequestProperty("Range",range)
                        checkResponse(connection)
                    } finally {connection.disconnect()}
                }
                check(relay.url.endsWith(".mp4"))
                request("HEAD",null){check(it.responseCode==200 && it.getHeaderField("Accept-Ranges")=="none")}
                request("GET","bytes=10-"){check(it.responseCode==416)}
                request("GET","bytes=0-"){
                    check(it.responseCode==200 && it.contentType=="video/mp4")
                    check(it.inputStream.use {input->input.readBytes()}.contentEquals(convertedVideo))
                }
                check(castRequests==listOf("HEAD $expected","GET $expected")){castRequests}
            }
            java.io.RandomAccessFile(encrypted,"rw").use {f->val b=f.read();f.seek(0);f.write(b xor 1)}
            check(runCatching {shelf.open("book-1").use {it.read()}}.isFailure)
            check(shelf.verify("book-1")=="damaged")
            shelf.remove("book-1")
            val text=JSONObject("""{"kind":"book","id":2,"format":"txt","title":"parts"}""")
            check(runCatching {shelf.download(text){n,_->if(n>12)error("paused")}}.isFailure)
            shelf.download(text){_,_->}
            check(requests==listOf(0,1,2,2,3)){requests.toString()}
            check(shelf.open("book-2").bufferedReader().use {it.readText()}=="part-0part-1part-2part-3")
            check(shelf.entry("book-2")!!.getJSONArray("offsets").length()==5)
            val priorEncryption=shelf.encrypted
            shelf.encrypted=true
            shelf.remove("book-2");requests.clear()
            check(runCatching {shelf.download(text){n,_->if(n>12)error("paused")}}.isFailure)
            val parent=shelf.importPart("local-1").file.parentFile!!
            check(java.io.File(parent,"book-2.parts").readBytes().first()==0.toByte())
            check(!shelf.partial("book-2").exists())
            shelf.download(text){_,_->}
            check(requests==listOf(0,1,2,2,3)){requests.toString()}
            check(shelf.open("book-2").bufferedReader().use {it.readText()}=="part-0part-1part-2part-3")
            shelf.encrypted=priorEncryption
            shelf.selectVolume("internal")
            check(shelf.open("book-2").bufferedReader().use {it.readText()}=="part-0part-1part-2part-3")
            shelf.importPart("local-123").output(false).use {it.write("portable".toByteArray())}
            shelf.finishImport(123,"test.txt","txt")
            check(LocalFormats.resolve("Quarterly.DOCX","application/octet-stream")=="docx")
            check(LocalFormats.resolve("photo.jpeg","image/jpeg")=="jpg")
            check(LocalFormats.resolve("unknown.apk","text/plain")==null)
            shelf.importPart("local-124").output(false).use {it.write(video)}
            shelf.finishImport(124,"resume.webm","webm")
            check(shelf.entry("local-124")!!.getBoolean("media"))
            check(other.file("local-124")==null)
            val archive=DocumentArchive(shelf);val bytesOut=java.io.ByteArrayOutputStream()
            check(archive.write(bytesOut)==2)
            val backup=bytesOut.toByteArray()
            check(runCatching {DocumentArchive(other).read(backup.inputStream()){true}}.isFailure)
            shelf.remove("local-123")
            shelf.remove("local-124")
            shelf.encrypted=true
            check(archive.read(backup.inputStream()){true}==2)
            check(shelf.entry("local-123")!!.has("vault"))
            shelf.encrypted=priorEncryption
            check(archive.read(backup.inputStream()){true}==0)
            val secret="fixture backup password".toCharArray()
            val encryptedBackup=java.io.ByteArrayOutputStream().let {out->
                check(BackupFiles.encrypt(out,secret).use(archive::write)==2)
                out.toByteArray()
            }
            val cache=targetContext.cacheDir
            check(BackupFiles.isEncrypted(encryptedBackup.inputStream().buffered()))
            check(!encryptedBackup.decodeToString().contains("test.txt"))
            shelf.remove("local-123");shelf.remove("local-124")
            fun invalid(content:ByteArray,password:CharArray=secret){
                check(runCatching {BackupFiles.restore(content.inputStream(),password,cache,archive){true}}.isFailure)
                check(shelf.entry("local-123")==null && shelf.entry("local-124")==null)
            }
            invalid(encryptedBackup,"incorrect password".toCharArray())
            invalid(encryptedBackup.copyOf(encryptedBackup.size-1))
            invalid(encryptedBackup+byteArrayOf(1))
            invalid(encryptedBackup.clone().also {it[it.lastIndex]=(it.last().toInt() xor 1).toByte()})
            check(runCatching {
                BackupFiles.restore(encryptedBackup.inputStream(),secret,cache,DocumentArchive(other)){true}
            }.isFailure)
            check(BackupFiles.restore(encryptedBackup.inputStream(),secret,cache,archive){true}==2)
            check(BackupFiles.restore(encryptedBackup.inputStream(),secret,cache,archive){true}==0)
            secret.fill('\u0000')
            check(shelf.open("local-123").bufferedReader().use {it.readText()}=="portable")
            check(runCatching {shelf.associate("local-123",21)}.isFailure && shelf.entry("book-21")==null)
            check(shelf.associate("local-123",20).getString("key")=="book-20")
            check(shelf.open("book-20").bufferedReader().use {it.readText()}=="portable")
            check(shelf.open("local-123").bufferedReader().use {it.readText()}=="portable")
            shelf.remove("book-20")
            check(shelf.entry("local-124")!!.getBoolean("media") && shelf.open("local-124").use{it.readBytes()}.contentEquals(video))
            if(testNarration)checkNarration(shelf)
            checkAudioReconnect(shelf, audioSynced, snapshotStarted, snapshotAdvanced, snapshotReturned, temporaryTicketFailure, rejectedAudioTicket, recoveredAt)
            checkVideoCheckpoint(shelf)
            checkLegacySiteSwitch()
            checkMobileLoginRecovery(site,verifier,oidcAccepted)
            checkHTTPSBookLink()
            checkWebViewCompatibility(site,reader)
            checkAlbumSubscriptions(shelf,albumAuthorized,albumTracks,albumRequests)
        } finally {
            server.close();responder.join(1000);shelf.clear()
            runOnMainSync { CookieManager.getInstance().setCookie(site.origin,"wacky_session=; Max-Age=0; Path=/") }
        }
    }

    private fun checkNarration(shelf:OfflineShelf) {
        val site=shelf.site
        val reader=shelf.reader
        val key="instrument-narration"
        val sites=targetContext.getSharedPreferences("sites",0)
        val origin=sites.getString("origin",null)
        val previous=sites.getString("reader",null)
        val activity=startActivitySync(Intent(targetContext,MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        val media=targetContext.getSystemService(android.media.session.MediaSessionManager::class.java)
        val automation=uiAutomation
        fun state(index:Int,offset:Int,text:String)=JSONObject().put("index",index).put("offset",offset)
            .put("fingerprint","1234").put("text",text)
        fun until(message:String,test:()->Boolean) {
            val end=android.os.SystemClock.elapsedRealtime()+16000
            var passed=test()
            while(!passed && android.os.SystemClock.elapsedRealtime()<end){Thread.sleep(100);passed=test()}
            check(passed){message}
        }
        fun controller()=media.getActiveSessions(null).firstOrNull {
            it.metadata?.getString(android.media.MediaMetadata.METADATA_KEY_TITLE)=="WackyBooks · 后台朗读"
        }
        try {
            automation.adoptShellPermissionIdentity("android.permission.MEDIA_CONTENT_CONTROL")
            runOnMainSync {
                sites.edit().putString("origin",site.origin).putString("reader",reader).commit()
                NarrationService.submit(activity,site,reader,JSONObject().put("key",key).put("version","v1").put("rate",1)
                    .put("parts",JSONArray().put(state(0,0,"Once upon a time.")).put(state(1,0,"The reader continues speaking. ".repeat(40)))))
                activity.moveTaskToBack(true);activity.finish()
            }
            until("TTS did not read the first paragraph with the activity closed"){
                NarrationService.bookmark(targetContext,site,reader,key,"v1")?.optInt("index")==1 &&
                    controller()?.playbackState?.state==android.media.session.PlaybackState.STATE_PLAYING
            }
            val session=requireNotNull(controller())
            val notice=targetContext.getSystemService(android.app.NotificationManager::class.java).activeNotifications
                .first {it.id==189}.notification
            check(notice.actions.size==2 && notice.extras.getParcelable<android.media.session.MediaSession.Token>(
                android.app.Notification.EXTRA_MEDIA_SESSION)!=null)
            val screen=targetContext.getSystemService(android.os.PowerManager::class.java)
            automation.executeShellCommand("input keyevent KEYCODE_SLEEP").close()
            until("Emulator screen stayed interactive"){!screen.isInteractive}
            session.transportControls.pause()
            until("Pause did not reach the foreground service"){
                session.playbackState?.state==android.media.session.PlaybackState.STATE_PAUSED
            }
            session.transportControls.play()
            until("Resume did not reach the foreground service"){
                session.playbackState?.state==android.media.session.PlaybackState.STATE_PLAYING
            }
            session.transportControls.stop()
            until("Stop did not remove the system media session"){controller()==null}
            check(NarrationService.bookmark(targetContext,site,reader,key,"v1")?.getInt("index")==1)
            check(NarrationService.bookmark(targetContext,site,reader,key,"v2")==null)
            check(NarrationService.bookmark(targetContext,site,"b".repeat(32),key,"v1")==null)
        } finally {
            targetContext.stopService(Intent(targetContext,NarrationService::class.java))
            automation.executeShellCommand("input keyevent KEYCODE_WAKEUP").close()
            automation.dropShellPermissionIdentity()
            NarrationService.forget(targetContext,site,reader)
            runOnMainSync {activity.finish();sites.edit().putString("origin",origin).putString("reader",previous).commit()}
        }
    }

    private fun checkDirectory(shelf:OfflineShelf,item:JSONObject,bytes:ByteArray,resetResume:()->()->Boolean) {
        val sites=targetContext.getSharedPreferences("sites",0)
        val origin=sites.getString("origin",null)
        val reader=sites.getString("reader",null)
        val default=shelf.destination
        val initial=android.provider.DocumentsContract.buildDocumentUri("com.android.externalstorage.documents","primary:Documents/WackyStorageCheck")
        val tree=android.provider.DocumentsContract.buildTreeDocumentUri("com.android.externalstorage.documents","primary:Documents/WackyStorageCheck")
        val flags=Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION
        val activity=startActivitySync(Intent(targetContext,MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        val host=activity as MainActivity
        val automation=uiAutomation
        fun until(message:String,test:()->Boolean) {
            val end=android.os.SystemClock.elapsedRealtime()+10000
            while(!test() && android.os.SystemClock.elapsedRealtime()<end)Thread.sleep(100)
            check(test()){message}
        }
        fun click(label:String){
            var pressed=false
            until("Cannot click picker action: $label"){
                if(!pressed) {
                    val nodes=automation.rootInActiveWindow?.findAccessibilityNodeInfosByText(label).orEmpty()
                    pressed=nodes.any { it.isEnabled && it.text?.toString()?.equals(label,true)==true &&
                        it.performAction(android.view.accessibility.AccessibilityNodeInfo.ACTION_CLICK) }
                }
                pressed
            }
        }
        fun pick(){
            runOnMainSync {
                sites.edit().putString("origin",shelf.site.origin).putString("reader",shelf.reader).commit()
                host.pickDownloadDirectory(shelf.site,shelf.reader,initial)
            }
            click("Use this folder")
            click("Allow")
            until("Folder permission was not saved"){
                targetContext.contentResolver.persistedUriPermissions.any {it.uri==tree && it.isWritePermission} &&
                    shelf.destination.startsWith("directory-")
            }
        }
        try {
            pick()
            val key="book-1"
            val target=shelf.destination
            val saved=shelf.entry(key)!!.getLong("saved")
            check(shelf.relocate(key,target,saved){true}=="moved")
            check(shelf.verify(key)=="ok" && shelf.file(key)==null)
            check(shelf.open(key,270000).use {it.readBytes()}.contentEquals(bytes.copyOfRange(270000,bytes.size)))
            val restarted=OfflineShelf(targetContext,shelf.site,shelf.reader)
            check(restarted.verify(key)=="ok")
            check(runCatching {shelf.download(item){n,_->if(n>=65536)error("paused")}}.isFailure)
            check(shelf.hasAttachment(key,"cover")==shelf.entry(key)!!.optBoolean("cover"))
            targetContext.contentResolver.releasePersistableUriPermission(tree,flags)
            check(shelf.verify(key)=="unavailable" && shelf.savedEntry(key)!!.getLong("saved")==saved)
            check(runCatching {shelf.download(item){_,_->}}.exceptionOrNull() is OfflineShelf.StorageUnavailable)
            pick()
            val resumed=resetResume()
            shelf.download(item){_,_->}
            check(resumed() && shelf.destination==target && shelf.verify(key)=="ok")
            check(shelf.relocate(key,default,shelf.entry(key)!!.getLong("saved")){true}=="moved")
            check(shelf.verify(key)=="ok" && shelf.file(key)!=null)
        } finally {
            shelf.selectVolume(default)
            runCatching {targetContext.contentResolver.releasePersistableUriPermission(tree,flags)}
            runOnMainSync {activity.finish();sites.edit().putString("origin",origin).putString("reader",reader).commit()}
        }
    }

    private fun checkAlbumSubscriptions(shelf:OfflineShelf,authorized:java.util.concurrent.atomic.AtomicBoolean,
                                        tracks:java.util.concurrent.atomic.AtomicInteger,requests:java.util.concurrent.atomic.AtomicInteger) {
        val c=targetContext
        val prefs=c.getSharedPreferences("sites",0)
        val previous=prefs.getString("origin",null) to prefs.getString("reader",null)
        val scheduler=c.getSystemService(android.app.job.JobScheduler::class.java)
        val albums=JSONArray().put(JSONObject().put("name","New & old").put("library","1"))
        val saved=c.getSharedPreferences("album-subscriptions",0)
        fun seen()=JSONArray(saved.getString(shelf.scope,"[]")).optJSONObject(0)?.optJSONArray("seen")?.length() ?:0
        fun until(description:String,met:()->Boolean) {
            val end=android.os.SystemClock.elapsedRealtime()+10000
            do {
                if(met())return
                Thread.sleep(50)
            } while(android.os.SystemClock.elapsedRealtime()<end)
            error(description)
        }
        fun forceJob(id:Int=AlbumSubscriptions.jobId) {
            val result=uiAutomation.executeShellCommand("cmd jobscheduler run -f ${c.packageName} $id")
            val output=android.os.ParcelFileDescriptor.AutoCloseInputStream(result).bufferedReader().use {it.readText()}
            check(output.contains("Running job")){output}
        }
        prefs.edit().putString("origin",shelf.site.origin).putString("reader",shelf.reader).commit()
        runOnMainSync {SiteProfiles.manager(shelf.site.origin).setCookie(shelf.site.origin,"wacky_session=subscribe; Path=/")}
        authorized.set(true)
        try {
            AlbumSubscriptions.configured(c,shelf,albums)
            val job=requireNotNull(scheduler.getPendingJob(AlbumSubscriptions.jobId))
            check(job.isPersisted && job.isPeriodic && job.intervalMillis==30*60*1000L)
            forceJob()
            until("First system job did not establish the baseline"){seen()==1}
            check(DownloadService.task(c,shelf,"track-40")==null)
            tracks.set(2)
            forceJob()
            until("Periodic job did not enqueue the new track"){seen()==2}
            val task=requireNotNull(DownloadService.task(c,shelf,"track-41"))
            check(task.optBoolean("automatic") && task.optString("format")=="wav")
            check(DownloadService.task(c,shelf,"track-40")==null)
            until("Completed subscription job did not release its check") {AlbumSubscriptions.checkAlbums(c,shelf)}
            check(DownloadService.task(c,shelf,"track-41")?.getLong("created")==task.getLong("created"))
            authorized.set(false);tracks.set(3)
            val previousRequests=requests.get()
            check(!AlbumSubscriptions.checkAlbums(c,shelf))
            check(requests.get()==previousRequests && seen()==2 && DownloadService.task(c,shelf,"track-42")==null)
            tracks.set(2);authorized.set(true)
            if(shelf.file("track-41")==null)forceJob(184)
            until("New track did not reach the offline shelf"){shelf.file("track-41")!=null}
            check(shelf.open("track-41").use { it.readNBytes(4).decodeToString() }=="RIFF")
            AlbumSubscriptions.configured(c,shelf,JSONArray())
            check(scheduler.getPendingJob(AlbumSubscriptions.jobId)==null)
        } finally {
            AlbumSubscriptions.forget(c,shelf)
            DownloadService.control(c,shelf.site,shelf.reader,JSONObject().put("action","cancel").put("key","track-41"),background=true)
            authorized.set(false)
            prefs.edit().putString("origin",previous.first).putString("reader",previous.second).commit()
        }
    }

    private fun checkHTTPSBookLink(){
        val bound="books.example.org"
        fun parse(url:String,active:String?=null,host:String?=bound)=HTTPSBookLink.parse(android.net.Uri.parse(url),active,host)
        val cold=requireNotNull(parse("https://$bound/open/book/37"))
        check(cold.site.origin=="https://$bound" && cold.route=="read/37")
        check(parse("https://$bound:443/open/book/37")?.id==37L)
        check(parse("https://$bound:8443/open/book/37")==null)
        check(parse("https://$bound:8443/open/book/37",active="https://$bound:8443",host=null)?.id==37L)
        for(bad in listOf("http://$bound/open/book/37","https://$bound.evil.test/open/book/37",
            "https://someone@$bound/open/book/37","https://$bound/open/book/0","https://$bound/open/book/37/extra",
            "https://$bound/open/book/%33%37","https://$bound/open/book/9223372036854775808"))check(parse(bad)==null){bad}
        @Suppress("DEPRECATION")
        val manifestHost=targetContext.packageManager.getApplicationInfo(targetContext.packageName,android.content.pm.PackageManager.GET_META_DATA)
            .metaData?.getString("org.wackybooks.APP_LINK_HOST")
        if(manifestHost==bound)check(parse("https://$bound/open/book/37",host=manifestHost)?.route=="read/37")
    }

    private fun checkWebViewCompatibility(site:Site,reader:String) {
        val actual=WebRuntime.detect()
        check(actual.available && actual.offlineAvailable)
        check(WebRuntime(true,true,false).offlineAvailable)
        check(!WebRuntime(true,true,false).isolatedProfiles)
        val route=android.net.Uri.parse(site.origin+"/#read/37")
        val browser=WebRuntime.browserIntent(route)
        check(browser.data==route && browser.selector?.hasCategory(Intent.CATEGORY_APP_BROWSER)==true)

        val prefs=targetContext.getSharedPreferences("sites",0)
        val names=listOf("origin","reader","route")
        val previous=names.associateWith {prefs.getString(it,null)}
        fun reset(){
            prefs.edit().putString("origin",site.origin).putString("reader",reader).putString("route","read/37").commit()
        }
        fun views(root:android.view.View):List<android.view.View> = listOf(root) +
            if(root is android.view.ViewGroup)(0 until root.childCount).flatMap {views(root.getChildAt(it))} else emptyList()
        fun launch(action:String?=null)=startActivitySync(Intent(targetContext,MainActivity::class.java)
            .setAction(action).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        fun nativeFallback(action:String?,label:String) {
            reset()
            val activity=launch(action)
            try {
                runOnMainSync {
                    val descendants=views(activity.window.decorView)
                    check(descendants.none {it is android.webkit.WebView})
                    check(descendants.filterIsInstance<android.widget.TextView>().any{it.text.contains(label)})
                    check(descendants.filterIsInstance<android.widget.Button>().any{it.text=="在浏览器打开"})
                }
                check(prefs.getString("reader",null)==reader && prefs.getString("route",null)=="read/37")
            } finally {runOnMainSync {activity.finish()};waitForIdleSync()}
        }
        try {
            webRuntime=WebRuntime.unavailable
            nativeFallback(null,"系统 WebView 无法启动")
            webRuntime=actual.copy(messages=false)
            nativeFallback("org.wackybooks.OFFLINE","离线书架需要支持原生消息")
            reset()
            val activity=launch()
            try {
                val evaluated=CountDownLatch(1)
                val value=java.util.concurrent.atomic.AtomicReference<String>()
                val deadline=android.os.SystemClock.elapsedRealtime()+10000
                while(evaluated.count>0 && android.os.SystemClock.elapsedRealtime()<deadline){
                    runOnMainSync {
                        views(activity.window.decorView).filterIsInstance<android.webkit.WebView>()
                            .firstOrNull {it.url==route.toString()}?.evaluateJavascript("typeof WackyBooksHost") {
                                value.set(it);evaluated.countDown()
                            }
                    }
                    evaluated.await(100,TimeUnit.MILLISECONDS)
                }
                check(value.get()=="\"undefined\""){"Web-only mode must load the selected route without a native bridge"}
            } finally {runOnMainSync {activity.finish()};waitForIdleSync()}
        } finally {
            webRuntime=null
            prefs.edit().apply {previous.forEach {(name,value)->putString(name,value)}}.commit()
        }
    }

    private fun checkMobileLoginRecovery(site:Site,verifier:String,accepted:CountDownLatch){
        if(!androidx.webkit.WebViewFeature.isFeatureSupported(androidx.webkit.WebViewFeature.WEB_MESSAGE_LISTENER))return
        val prefs=targetContext.getSharedPreferences("sites",0)
        val previous=prefs.getString("origin",null)
        val pending=MobileLoginState.Pending(site.origin,verifier,System.currentTimeMillis())
        val other=Site("http://127.0.0.98:8080")
        check(MobileLoginState.save(targetContext,pending.copy(started=System.currentTimeMillis()-MobileLoginState.maxAgeMs-1000)))
        check(MobileLoginState.load(targetContext,site.origin)==null)
        check(MobileLoginState.save(targetContext,pending))
        check(MobileLoginState.load(targetContext,other.origin)==null)
        val bad=android.net.Uri.parse("wackybooks://oidc?challenge=wrong&code=A1B2C3D4")
        check(MobileLoginState.load(targetContext,site.origin)?.code(bad)==null)
        val uri=android.net.Uri.parse("wackybooks://oidc?challenge="+pending.challenge+"&code=A1B2C3D4")
        prefs.edit().putString("origin",site.origin).commit()
        val activity=startActivitySync(Intent(targetContext,MainActivity::class.java).setData(uri).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        try {
            check(accepted.await(15,TimeUnit.SECONDS)){"Recreated activity did not redeem the stored OIDC request"}
            val deadline=android.os.SystemClock.elapsedRealtime()+5000
            while(MobileLoginState.load(targetContext,site.origin)!=null && android.os.SystemClock.elapsedRealtime()<deadline)Thread.sleep(50)
            check(MobileLoginState.load(targetContext,site.origin)==null){"Successful OIDC request was not removed"}
        }finally{
            runOnMainSync {activity.finish()}
            prefs.edit().putString("origin",previous).commit()
            MobileLoginState.forget(targetContext,site.origin)
        }
    }

    private fun checkLegacySiteSwitch(){
        val first=Site("http://127.0.0.99:8080")
        val second=Site("http://127.0.0.99:9090")
        val tokenA="wacky_session="+"c".repeat(64)
        val tokenB="wacky_session="+"d".repeat(64)
        if(!SiteProfiles.supported())return // The fallback is tested in a disposable cookie manager.
        val name="legacy-site-test-"+System.nanoTime()
        lateinit var jar:CookieManager
        runOnMainSync {jar=androidx.webkit.ProfileStore.getInstance().getOrCreateProfile(name).cookieManager}
        fun cookie(site:Site)=SiteProfiles.guardedCookie(jar,site.origin)
        fun setCookie(origin:String,value:String){
            val done=CountDownLatch(1)
            runOnMainSync {jar.setCookie(origin,value+"; Path=/; HttpOnly; SameSite=Strict"){if(it)done.countDown()}}
            check(done.await(10,TimeUnit.SECONDS))
        }
        fun move(old:Site,target:Site){
            val done=CountDownLatch(1)
            runOnMainSync {SiteProfiles.switchLegacy(targetContext,old,target,{true},jar){ok->if(ok)done.countDown()}}
            check(done.await(10,TimeUnit.SECONDS))
        }
        try {
            LegacySiteSessions.forget(targetContext,first.origin)
            LegacySiteSessions.forget(targetContext,second.origin)
            setCookie(first.origin,tokenA)
            move(first,second)
            check(cookie(first)==null && cookie(second)==null)
            val sealed=targetContext.getSharedPreferences("legacy-site-sessions",0).getString(first.origin,null)
            check(sealed!=null && !sealed.contains(tokenA))
            // Encrypted credentials cannot be restored for a different port.
            targetContext.getSharedPreferences("legacy-site-sessions",0).edit().putString(second.origin,sealed).commit()
            check(LegacySiteSessions.cookie(targetContext,second.origin)==null)
            setCookie(second.origin,tokenB)
            move(second,first)
            check(cookie(first)==tokenA && cookie(second)==null)
            move(first,second)
            check(cookie(first)==null && cookie(second)==tokenB)
            runOnMainSync {jar.setCookie(second.origin,"wacky_session=; Max-Age=0; Path=/")}
            LegacySiteSessions.forget(targetContext,second.origin)
            move(second,first)
            move(first,second)
            check(cookie(second)==null)
        }finally{
            runOnMainSync {
                SiteProfiles.resetLegacyGuard()
                androidx.webkit.ProfileStore.getInstance().deleteProfile(name)
            }
            LegacySiteSessions.forget(targetContext,first.origin)
            LegacySiteSessions.forget(targetContext,second.origin)
        }
    }

    @androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)
    private fun checkVideoCheckpoint(shelf: OfflineShelf) {
        runOnMainSync { SiteProfiles.manager(shelf.site.origin).setCookie(shelf.site.origin,"wacky_session=fixture; Path=/") }
        shelf.download(JSONObject("""{"kind":"book","id":9,"format":"webm","title":"Resume","subtitle":"fixture"}""")) { _, _ -> }
        val vtt="WEBVTT\n\n00:00:01.000 --> 00:00:03.000\nSubtitle fixture\n\n"
        val timeline=VideoSubtitles.read(vtt.byteInputStream())
        check(timeline.text(750,0).isEmpty() && timeline.text(750,-500)=="Subtitle fixture")
        check(timeline.text(3000,0).isEmpty() && timeline.text(3000,500)=="Subtitle fixture")
        check(!shelf.subtitle("book-9").exists() && shelf.hasAttachment("book-9","subtitle"))
        val style=targetContext.getSharedPreferences("video-subtitles",0)
        val savedStyle=style.all
        style.edit().putString("color","yellow").putBoolean("top",true).putInt("size",26).commit()
        val repair=requireNotNull(shelf.compatibleVideoRequest("book-9"))
        check(repair.getBoolean("video") && repair.getBoolean("convert") && repair.getString("format")=="webm")
        check(shelf.compatibleVideoRequest("local-124")==null)
        val activity=startActivitySync(Intent(targetContext,MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        val reports=java.util.concurrent.CopyOnWriteArrayList<JSONObject>()
        lateinit var panel:VideoPanel
        try {
            runOnMainSync {
                panel=VideoPanel(activity,shelf.site,JSONObject().put("id",9).put("position",2),shelf,{reports.add(it)},{})
                activity.setContentView(panel)
                panel.play(false)
            }
            fun seekBar(view:android.view.View):android.widget.SeekBar? {
                if(view is android.widget.SeekBar)return view
                if(view is android.view.ViewGroup) for(i in 0 until view.childCount)seekBar(view.getChildAt(i))?.let{return it}
                return null
            }
            fun subtitleView(view:android.view.View):android.widget.TextView? {
                if(view is android.widget.TextView && view.contentDescription=="离线字幕")return view
                if(view is android.view.ViewGroup)for(i in 0 until view.childCount)subtitleView(view.getChildAt(i))?.let{return it}
                return null
            }
            val bar=requireNotNull(seekBar(panel))
            val deadline=System.nanoTime()+TimeUnit.SECONDS.toNanos(10)
            var ready=false
            while(!ready && System.nanoTime()<deadline){
                runOnMainSync { ready=bar.max>=11 && bar.progress==2 && subtitleView(panel)?.text?.toString()=="Subtitle fixture" }
                if(!ready)Thread.sleep(50)
            }
            check(ready && reports.isEmpty()){"Automatic resume or subtitle playback failed: $reports"}
            runOnMainSync {
                val subtitle=requireNotNull(subtitleView(panel))
                check(subtitle.currentTextColor==0xffffe477.toInt())
                check((subtitle.layoutParams as android.widget.FrameLayout.LayoutParams).gravity and android.view.Gravity.VERTICAL_GRAVITY_MASK==android.view.Gravity.TOP)
            }
            runOnMainSync {
                val progress=android.view.accessibility.AccessibilityNodeInfo.AccessibilityAction.ACTION_SET_PROGRESS
                val args=Bundle().apply {putFloat(android.view.accessibility.AccessibilityNodeInfo.ACTION_ARGUMENT_PROGRESS_VALUE,7f)}
                check(bar.performAccessibilityAction(progress.id,args))
                panel.checkpoint()
                panel.close()
            }
            check(reports.size>=2 && reports.all {it.optLong("position")==7L} && reports.last().optBoolean("closed")){"Unexpected seek checkpoint: $reports"}
            val ended=CountDownLatch(1)
            val restarted=CountDownLatch(1)
            runOnMainSync {
                panel=VideoPanel(activity,shelf.site,JSONObject().put("id",9).put("position",11),shelf,{event->
                    if(event.optInt("progress")==100)ended.countDown()
                    if(ended.count==0L && event.optInt("position",-1)==0 && event.optInt("progress",100)<100)restarted.countDown()
                },{})
                activity.setContentView(panel)
                panel.play()
            }
            check(ended.await(15,TimeUnit.SECONDS)){"Native video did not reach its end"}
            fun playbackButton(view:android.view.View):android.widget.Button? {
                if(view is android.widget.Button && view.text.toString() in listOf("播放","暂停"))return view
                if(view is android.view.ViewGroup)for(i in 0 until view.childCount)playbackButton(view.getChildAt(i))?.let{return it}
                return null
            }
            runOnMainSync {check(requireNotNull(playbackButton(panel)).performClick())}
            check(restarted.await(10,TimeUnit.SECONDS)){"Native replay did not restart from the beginning"}
            runOnMainSync {panel.close()}
            val failed=CountDownLatch(1)
            val original=shelf.file("book-9") ?: error("Video fixture missing")
            original.writeBytes(ByteArray(1024))
            runOnMainSync {
                panel=VideoPanel(activity,shelf.site,JSONObject().put("id",9).put("position",0),shelf,{event->
                    if(event.optBoolean("offlineFailure"))failed.countDown()
                },{panel.close()})
                activity.setContentView(panel)
                panel.play()
            }
            check(failed.await(15,TimeUnit.SECONDS)){"Offline Media3 decode error did not reach the reader"}

        } finally {
            runOnMainSync { panel.close();activity.finish() }
            style.edit().clear().apply {
                for((key,value) in savedStyle)when(value){
                    is String -> putString(key,value)
                    is Int -> putInt(key,value)
                    is Boolean -> putBoolean(key,value)
                }
            }.commit()
        }
    }

    private fun checkAudioReconnect(shelf: OfflineShelf, audioSynced: CountDownLatch,
                                    snapshotStarted: CountDownLatch, snapshotAdvanced: CountDownLatch,
                                    snapshotReturned: CountDownLatch, temporaryFailure:java.util.concurrent.atomic.AtomicBoolean,
                                    rejectedTicket:java.util.concurrent.atomic.AtomicBoolean,
                                    recoveredAt:List<String>) {
        val site = shelf.site
        shelf.download(JSONObject("""{"kind":"track","id":8,"format":"wav","title":"Reconnect"}""")) { _, _ -> }
        val sites = targetContext.getSharedPreferences("sites", 0)
        val previousOrigin = sites.getString("origin", null)
        val previousReader = sites.getString("reader", null)
        val previousLock=sites.getBoolean("lock",false)
        val pending = targetContext.getSharedPreferences("pending-audio", 0)
        val storageKey = "${site.origin}|${shelf.reader}|8"
        val activity = startActivitySync(Intent(targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        try {
            runOnMainSync {
                sites.edit().putString("origin", site.origin).putString("reader", shelf.reader).commit()
                SiteProfiles.manager(site.origin).setCookie(site.origin, "wacky_session=; Max-Age=0; Path=/")
                check(site.cookie() == null)
                PlaybackService.dispatch(activity, site, JSONObject().put("action", "load").put("reader", shelf.reader)
                    .put("id", 8).put("local", true).put("queue", JSONArray().put(8)))
            }
            val end = android.os.SystemClock.elapsedRealtime() + 15000
            while (!pending.contains(storageKey) && android.os.SystemClock.elapsedRealtime() < end) Thread.sleep(100)
            check(pending.contains(storageKey)) { "Missing progress recorded offline" }
            check(pending.getString(storageKey,"")!!.startsWith("vault:"))
            check(JSONObject(requireNotNull(PendingAudio(targetContext).get(storageKey))).getJSONObject("data").has("Position"))
            runOnMainSync { SiteProfiles.manager(site.origin).setCookie(site.origin, "wacky_session=renewed; Path=/") }
            check(audioSynced.await(15, TimeUnit.SECONDS)) { "Offline progress was not uploaded after the cookie returned" }
            runOnMainSync {
                val item=JSONObject("""{"ID":19,"Kind":"music","Title":"Snapshot start","Format":"wav","Seconds":20}""")
                val record=JSONObject("""{"Revision":1,"Position":0,"ContentVersion":"v1"}""")
                PlaybackService.dispatch(activity,site,JSONObject().put("action","load").put("reader",shelf.reader)
                    .put("item",item).put("filter","album=changed").put("index",0).put("total",3).put("record",record)
                    .put("snapshot","test-snapshot").put("ids",JSONArray().put(19).put(17).put(18)))
            }
            check(snapshotStarted.await(15,TimeUnit.SECONDS)){"Snapshot did not start by ID"}
            val widget=LibraryWidget()
            runOnMainSync {
                sites.edit().putBoolean("lock",true).commit()
                val views=widget.views(activity,true).apply(activity,null)
                check(views.findViewById<android.view.View>(R.id.transport).visibility==android.view.View.GONE)
                widget.onReceive(activity,Intent("org.wackybooks.NEXT"))
            }
            check(!snapshotAdvanced.await(500,TimeUnit.MILLISECONDS)){"Locked widget changed the queue"}
            runOnMainSync {
                sites.edit().putBoolean("lock",false).commit()
                val views=widget.views(activity,true).apply(activity,null)
                check(!views.findViewById<android.view.View>(R.id.previous).isEnabled)
                check(views.findViewById<android.view.View>(R.id.next).isEnabled)
                check(views.findViewById<android.view.View>(R.id.transport).visibility==android.view.View.VISIBLE)
                widget.onReceive(activity,Intent("org.wackybooks.NEXT"))
            }
            check(snapshotAdvanced.await(15,TimeUnit.SECONDS)){"Snapshot did not skip the unavailable slot"}
            runOnMainSync {
                val views=widget.views(activity,false).apply(activity,null)
                check(views.findViewById<android.view.View>(R.id.previous).isEnabled)
                check(!views.findViewById<android.view.View>(R.id.next).isEnabled)
                check(views.findViewById<android.view.View>(R.id.offline).visibility==android.view.View.VISIBLE)
            }

            val observer=PlaybackService.observer
            try {
                for(id in listOf(20L,21L)) {
                    val interrupted=CountDownLatch(1)
                    runOnMainSync {
                        temporaryFailure.set(true)
                        PlaybackService.observer={origin,raw->
                            val state=JSONObject(raw)
                            if(origin==site.origin && state.optJSONObject("item")?.optLong("ID")==id && state.optBoolean("retryAvailable") && state.optDouble("position")==4.0)
                                interrupted.countDown()
                        }
                        val item=JSONObject().put("ID",id).put("Kind","music").put("Title","Recovery").put("Format","wav").put("Seconds",20)
                        val record=JSONObject("""{"Revision":1,"Position":4,"ContentVersion":"v1"}""")
                        PlaybackService.dispatch(activity,site,JSONObject().put("action","load").put("reader",shelf.reader)
                            .put("item",item).put("filter","").put("index",0).put("total",1).put("record",record).put("quality","mp3"))
                    }
                    check(interrupted.await(15,TimeUnit.SECONDS)){"Playback did not preserve the interrupted position"}
                    runOnMainSync {
                        if(id==21L)PlaybackService.dispatch(activity,site,JSONObject().put("action","pause").put("reader",shelf.reader))
                        temporaryFailure.set(false)
                        PlaybackService.reconnect(site,shelf.reader)
                    }
                    if(id==21L){
                        Thread.sleep(2500)
                        check(recoveredAt.none{it.startsWith("/api/audio/file?id=21&")}){"Paused playback resumed automatically"}
                        runOnMainSync {PlaybackService.dispatch(activity,site,JSONObject().put("action","retry").put("reader",shelf.reader))}
                    }
                    val resumedPath="/api/audio/file?id=$id&compat=mp3&start=4.0"
                    val deadline=android.os.SystemClock.elapsedRealtime()+15000
                    while(resumedPath !in recoveredAt && android.os.SystemClock.elapsedRealtime()<deadline)Thread.sleep(100)
                    check(resumedPath in recoveredAt){"Audio did not resume at the original position: $recoveredAt"}
                }
                check(rejectedTicket.get()){"Audio ticket renewal was not exercised"}
            } finally {runOnMainSync {PlaybackService.observer=observer}}

        } finally {
            runOnMainSync {
                activity.stopService(Intent(activity, PlaybackService::class.java))
                activity.finish()
                sites.edit().putString("origin",previousOrigin).putString("reader",previousReader).putBoolean("lock",previousLock).commit()
                SiteProfiles.manager(site.origin).setCookie(site.origin, "wacky_session=; Max-Age=0; Path=/")
            }
            pending.edit().remove(storageKey).commit()
        }
    }
}
