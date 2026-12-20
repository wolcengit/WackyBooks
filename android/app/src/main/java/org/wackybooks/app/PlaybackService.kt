package org.wackybooks.app

import android.content.Context
import android.content.Intent
import android.net.ConnectivityManager
import android.net.Network
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import androidx.media3.common.*
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.source.ProgressiveMediaSource
import androidx.media3.session.MediaSession
import androidx.media3.session.MediaSessionService
import org.json.JSONObject
import java.io.EOFException
import java.net.SocketException
import java.net.SocketTimeoutException
import java.net.UnknownHostException
import java.util.UUID
import java.util.concurrent.Executors
import kotlin.math.max

/** Playback is owned by this service even when the activity has been destroyed. */
@androidx.media3.common.util.UnstableApi
class PlaybackService : MediaSessionService() {
    companion object {
        @Volatile var online=false
        var observer: ((String,String) -> Unit)? = null
        private var service: PlaybackService? = null
        data class WidgetState(val playing:Boolean,val previous:Boolean,val next:Boolean)
        private fun widgetOwner(context:Context):PlaybackService? {
            val owner=service ?:return null
            val t=owner.track ?:return null
            val prefs=context.getSharedPreferences("sites",0)
            if(prefs.getBoolean("lock",false) || t.reader!=prefs.getString("reader",null) || t.site.origin!=prefs.getString("origin",null))return null
            return owner
        }
        fun widgetState(context:Context):WidgetState? {
            val owner=widgetOwner(context) ?:return null
            val t=owner.track ?:return null
            val wrap=t.total>1 && owner.mode in listOf("loop","random")
            return WidgetState(owner.player.isPlaying,wrap || t.index>0,wrap || t.index+1<t.total)
        }
        fun widgetCommand(context:Context,action:String){
            val owner=widgetOwner(context) ?:return
            val state=widgetState(context) ?:return
            when(action){
                "toggle" -> if(state.playing)owner.pausePlayback() else owner.playPlayback()
                "previous" -> if(state.previous)owner.step(-1)
                "next" -> if(state.next)owner.step(1)
            }
        }
        fun reconnect(site:Site,reader:String){
            val owner=service ?: return
            val t=owner.track ?: return
            if(t.reader==reader && t.site.origin==site.origin) {
                if(t.pending!=null)owner.save()
                owner.retryConnection(automatic=true)
            }
        }
        // Wait behind the last persisted playback snapshot before reporting logout losses.
        fun finishWrites(done:()->Unit) {
            val owner=service ?: return done()
            owner.io.execute {owner.handler.post {done()}}
        }
        fun ownsPending(site: Site, reader: String, id: Long): Boolean =
            service?.track?.let { it.site.origin == site.origin && it.reader == reader && it.id == id } == true
        fun dispatch(context: Context, site: Site, data: JSONObject) {
            if (data.optString("action")=="load") {
                context.startService(Intent(context,PlaybackService::class.java)
                    .putExtra("origin",site.origin).putExtra("data",data.toString()))
            } else service?.takeIf { it.track?.site?.origin==site.origin }?.command(data)
        }
    }

    private class Track(val site: Site, val item: JSONObject, val filter: String, val index: Int, val total: Int,
                        val reader: String, @Volatile var cookie: String, @Volatile var record: JSONObject, val queue: List<Long>?=null,
                        val onlineIds: List<Long>?=null, val snapshot: String="") {
        var local=false
        val id=item.getLong("ID")
        val storageKey="${site.origin}|${reader}|$id"
        var duration=max(item.optDouble("Seconds",0.0),record.optDouble("Duration",0.0))
        var offset=0.0
        var output="direct"
        var ticket=""
        private var expires=0L
        @Volatile var conflict: JSONObject?=null
        @Volatile var pending: JSONObject?=null
        var lastPosition = -1.0
        @Synchronized fun authorize(force: Boolean=false): String {
            val currentCookie=site.cookie() ?: throw ResponseError(401)
            if(currentCookie!=cookie || force){cookie=currentCookie;expires=0L}
            if(SystemClock.elapsedRealtime()>=expires) {
                val grant=site.json("/api/audio/ticket",JSONObject(),cookie=cookie)
                if(grant.getString("readerKey")!=reader || site.cookie()!=cookie) throw ResponseError(403)
                ticket=grant.getString("token")
                expires=SystemClock.elapsedRealtime()+15*60*1000
            }
            return ticket
        }
    }
    private val pendingStore by lazy { getSharedPreferences("pending-audio", MODE_PRIVATE) }
    private val handler=Handler(Looper.getMainLooper())
    private val io=Executors.newSingleThreadExecutor()
    private lateinit var player: ExoPlayer
    private lateinit var session: MediaSession
    @Volatile private var track: Track?=null
    private var mode="order"
    private var quality="auto"
    private var nextSave=0L
    private var generation=0
    private var sleepUntil=0L
    private var ready=false
    private var error=""
    private var changing=false
    private var reconnectAttempts=0

    private class Interrupted(val track:Track,val seconds:Double,val output:String,var resume:Boolean,val auth:Boolean)
    private var interrupted:Interrupted?=null
    private var wantedPlay=false
    private var callbackRegistered=false
    private val connectivity by lazy {getSystemService(ConnectivityManager::class.java)}
    private val network=object:ConnectivityManager.NetworkCallback(){
        override fun onAvailable(network:Network) {handler.post{
            if(service===this@PlaybackService){
                if(track?.pending!=null)save()
                retryConnection(automatic=true)
            }
        }}
    }
    private fun causeStatus(error:Throwable):Int? = generateSequence(error){ it.cause }.take(12)
        .filterIsInstance<ResponseError>().firstOrNull()?.status
    private fun connectionFailure(error:Throwable):Boolean {
        val status=causeStatus(error)
        if(status!=null)return status in listOf(401,408,429) || status>=500
        return generateSequence(error){it.cause}.take(12).any{
            it is SocketException || it is SocketTimeoutException || it is UnknownHostException || it is EOFException
        }
    }
    private fun rememberInterruption(t:Track,at:Double,resume:Boolean,auth:Boolean){
        if(track!==t||t.local)return
        ready=false;changing=false
        val saved=Interrupted(t,at,t.output,resume,auth)
        interrupted=saved
        val version=generation
        if(auth){error="播放凭据已失效，重新登录后可继续当前曲目"}
        else if(resume && reconnectAttempts<5){
            val attempt=++reconnectAttempts
            error="连接中断，正在重试 $attempt/5"
            handler.postDelayed({
                if(generation==version && interrupted===saved && saved.resume)retryConnection(automatic=true,reset=false)
            },1000L shl attempt)
        }else error="连接中断，可以重试继续当前曲目"
        publish()
    }
    private fun retryConnection(automatic:Boolean,reset:Boolean=true):Boolean {
        val saved=interrupted ?: return false
        if(saved.track!==track || saved.track.conflict!=null || stalePending(saved.track))return false
        if(automatic && (!saved.resume || saved.auth && saved.track.site.cookie().isNullOrEmpty()))return false
        if(reset)reconnectAttempts=0
        load(saved.track,saved.seconds,saved.resume||!automatic,saved.output,retrying=true)
        return true
    }
    private fun pausePlayback(){
        wantedPlay=false;interrupted?.resume=false;player.pause()
    }
    private fun playPlayback(){
        val t=track ?: return
        if(t.conflict!=null || stalePending(t))return
        if(retryConnection(automatic=false))return
        if(player.playerError!=null)load(t,position(t),true)
        else if(player.playbackState==Player.STATE_ENDED)load(t,0.0,true)
        else {wantedPlay=true;player.play()}
    }

    override fun onCreate() {
        super.onCreate()
        service=this
        player=ExoPlayer.Builder(this).build().apply {
            setAudioAttributes(AudioAttributes.DEFAULT,true)
            setHandleAudioBecomingNoisy(true)
            setWakeMode(C.WAKE_MODE_LOCAL)
            addListener(object: Player.Listener {
                override fun onPlaybackStateChanged(state: Int) {
                    val t=track ?: return
                    if (state==Player.STATE_READY) {
                        reconnectAttempts=0
                        ready=true
                        if (duration>0 && (t.output=="direct" || t.duration<=0)) t.duration=t.offset+duration/1000.0
                    }
                    if (state==Player.STATE_ENDED && ready) {
                        save(true)
                        ready=false
                        step(1,true)
                    }
                    publish()
                }
                override fun onIsPlayingChanged(isPlaying: Boolean) {
                    if (!isPlaying && ready && !changing) save()
                    LibraryWidget.refresh(this@PlaybackService)
                    publish()
                }
                override fun onPlayerError(e: PlaybackException) {
                    val t=track ?: return
                    val status=causeStatus(e)
                    if(!t.local && (connectionFailure(e) || e.errorCode in 2000..2002 && status==null)){
                        if(ready)save()
                        rememberInterruption(t,position(t),wantedPlay,status==401)
                    } else if(t.queue==null && quality=="auto" && t.output!="mp3" && status==null) {
                        load(t,position(t),wantedPlay,"mp3")
                    } else {
                        error=if(status in listOf(403,404))"曲目已移除或无权访问" else "音频无法播放，请检查文件或切换输出格式"
                        publish()
                    }
                }
            })
        }
        val controls = object : ForwardingPlayer(player) {
            override fun getAvailableCommands(): Player.Commands = super.getAvailableCommands().buildUpon()
                .add(Player.COMMAND_SEEK_TO_NEXT).add(Player.COMMAND_SEEK_TO_PREVIOUS)
                .add(Player.COMMAND_SEEK_TO_NEXT_MEDIA_ITEM).add(Player.COMMAND_SEEK_TO_PREVIOUS_MEDIA_ITEM)
                .build()
            override fun isCommandAvailable(command: Int) = availableCommands.contains(command)
            override fun play() = playPlayback()
            override fun pause() = pausePlayback()
            override fun setPlayWhenReady(playWhenReady:Boolean) {if(playWhenReady)playPlayback() else pausePlayback()}
            override fun seekToNext() = step(1)
            override fun seekToNextMediaItem() = step(1)
            override fun seekToPrevious() = step(-1)
            override fun seekToPreviousMediaItem() = step(-1)
        }
        session=MediaSession.Builder(this,controls).build()
        callbackRegistered=runCatching {connectivity.registerDefaultNetworkCallback(network)}.isSuccess
        handler.post(tick)
    }
    override fun onGetSession(controllerInfo: MediaSession.ControllerInfo) = session

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val raw=intent?.getStringExtra("data")
        if (raw==null) return super.onStartCommand(intent,flags,startId)
        val site=Site(intent.getStringExtra("origin")!!)
        val d=JSONObject(raw)
        val reader=d.optString("reader")
        val prefs=getSharedPreferences("sites",0)
        if(reader!=prefs.getString("reader",null) || site.origin!=prefs.getString("origin",null)) return START_NOT_STICKY
        val cookie=site.cookie().orEmpty()
        val t=if(d.optBoolean("local")) {
            val shelf=OfflineShelf(this,site,reader)
            val q=d.optJSONArray("queue") ?: return START_NOT_STICKY
            val ids=(0 until q.length()).map { q.optLong(it) }.filter {it>0}.distinct()
            localTrack(shelf,ids,ids.indexOf(d.optLong("id"))) ?: return START_NOT_STICKY
        } else {
            if(cookie.isEmpty()) return START_NOT_STICKY
            val item=d.getJSONObject("item")
            val index=d.getInt("index")
            val tag=d.optString("snapshot")
            val ordered=d.optJSONArray("ids")?.let { array ->
                if(array.length() !in 1..10_000 || tag.length !in 1..80)return START_NOT_STICKY
                (0 until array.length()).map { array.optLong(it) }.also { ids ->
                    if(ids.any {it<=0} || ids.toSet().size!=ids.size || ids.getOrNull(index)!=item.optLong("ID"))return START_NOT_STICKY
                }
            }
            Track(site,item,d.getString("filter"),index,ordered?.size?:d.getInt("total"),reader,cookie,
                d.getJSONObject("record"),onlineIds=ordered,snapshot=tag)
        }
        save()
        reconnectAttempts=0
        mode=d.optString("mode","order")
        quality=d.optString("quality","auto")
        player.setPlaybackSpeed(d.optDouble("rate",1.0).toFloat().coerceIn(0.5f,3f))
        load(t,resumeAt(t),d.optBoolean("autoplay",true))
        return START_NOT_STICKY
    }

    private fun localTrack(shelf:OfflineShelf,ids:List<Long>,index:Int):Track? {
        val id=ids.getOrNull(index) ?: return null
        val meta=shelf.entry("track-$id") ?: return null
        val item=JSONObject().put("ID",id).put("Kind","music").put("Title",meta.optString("title"))
            .put("Artist",meta.optString("artist")).put("Album",meta.optString("album")).put("Format",meta.optString("format"))
        val t=Track(shelf.site,item,"",index,ids.size,shelf.reader,shelf.site.cookie().orEmpty(),meta.getJSONObject("record"),ids)
        val entry=pendingStore.getString(t.storageKey,null)?.let { JSONObject(it) }
        val pending=entry?.optJSONObject("data")
        t.conflict=entry?.optJSONObject("conflict")
        t.pending=pending
        if(pending!=null && pending.optString("ContentVersion")==t.record.optString("ContentVersion")) {
            t.duration=pending.optDouble("Duration",t.duration)
            t.record.put("Revision",pending.getLong("BaseRevision"))
        }
        return t
    }
    private fun stalePending(t: Track): Boolean =
        t.pending?.optString("ContentVersion")?.let { it != t.record.optString("ContentVersion") } == true

    private fun versionConflict(t: Track): Boolean = stalePending(t) ||
        t.conflict?.optString("ContentVersion")?.let { it != t.record.optString("ContentVersion") } == true

    private fun resumeAt(t: Track): Double {
        val record = t.pending?.takeUnless { stalePending(t) } ?: t.record
        val seconds=record.optDouble("Position",0.0)
        return if (t.duration>0 && seconds>=t.duration) 0.0 else seconds
    }
    private fun position(t:Track) = (t.offset+player.currentPosition.coerceAtLeast(0)/1000.0)
        .coerceAtMost(if (t.duration>0) t.duration else Double.MAX_VALUE)

    private fun load(t:Track, seconds:Double, autoplay:Boolean, forced:String?=null, retrying:Boolean=false) {
        interrupted=null
        wantedPlay=autoplay
        if(!retrying)reconnectAttempts=0
        val version=++generation
        changing=true
        ready=false
        player.stop()
        track=t
        LibraryWidget.refresh(this)
        error=""
        t.output=forced ?: if (quality!="auto") quality else if (t.item.optBoolean("Cue")) "flac" else "direct"
        t.offset=if (t.output=="direct") 0.0 else seconds
        val shelf=OfflineShelf(this,t.site,t.reader)
        if(t.queue==null && t.index+1<t.total && mode=="order" && getSharedPreferences("downloads",0).getBoolean(shelf.scope+"prefetch",false)) {
            covers.execute {runCatching {
                val next=t.onlineIds?.let { ids -> onlineSlots(t,listOf(ids[t.index+1])).optJSONObject(0) }
                    ?: if(t.onlineIds==null)t.site.json("/api/audio?kind=music&view=tracks&limit=1&offset="+(t.index+1)+"&"+t.filter,ticket=t.authorize())
                          .getJSONArray("items").optJSONObject(0) else null
                if(next==null)return@runCatching
                val id=next.getLong("ID");val format=next.getString("Format")
                if(track!==t || shelf.file("track-$id")!=null || !getSharedPreferences("downloads",0).getBoolean(shelf.scope+"prefetch",false))return@execute
                val item=JSONObject().put("id",id).put("kind","track").put("format",format).put("title",next.optString("Title"))
                    .put("artist",next.optString("Artist")).put("album",next.optString("Album")).put("order",t.index+1)
                    .put("cue",next.optBoolean("Cue")).put("convert",format !in listOf("mp3","mp4","m4a","aac","wav","flac","ogg","opus"))
                DownloadService.control(this,t.site,t.reader,JSONObject().put("action","enqueue").put("items",org.json.JSONArray().put(item)))
            }}
        }
        val key="track-"+t.id
        val cached=if(forced==null && (t.queue!=null || quality=="auto")) shelf.entry(key) else null
        val file=if(cached?.optJSONObject("record")?.optString("ContentVersion")==t.record.optString("ContentVersion")) shelf.file(key) else null
        t.local=file!=null
        if(file!=null) {
            t.output="direct";t.offset=0.0
            val metadata=MediaMetadata.Builder().setTitle(t.item.optString("Title")).setArtist(t.item.optString("Artist")).setAlbumTitle(t.item.optString("Album"))
            runCatching {shelf.openAttachment(key,"cover",1024*1024)?.use {
                metadata.setArtworkData(it.readBytes(),MediaMetadata.PICTURE_TYPE_FRONT_COVER)
            }}
            val media=MediaItem.Builder().setMediaId(t.id.toString()).setUri(android.net.Uri.fromFile(file)).setMediaMetadata(metadata.build()).build()
            player.setMediaSource(ShelfSource.factory(shelf,key).createMediaSource(media),(seconds*1000).toLong());player.prepare();player.playWhenReady=autoplay && t.conflict==null && !stalePending(t)
            nextSave=SystemClock.elapsedRealtime()+5000;changing=false;publish();return
        }
        if(t.queue!=null) { changing=false;error="离线文件已移除";publish();return }
        val path="/api/audio/file?id="+t.id
        io.execute {
            try {
                val ticket=t.authorize()
                if (t.duration<=0 && t.output!="direct") {
                    t.duration=t.site.json("$path&info=1",ticket=ticket).optDouble("Seconds",0.0)
                }
                handler.post {
                    if (generation!=version) return@post
                    val query=if (t.output=="direct") "" else "&compat=${t.output}&start=$seconds"
                    val metadata=MediaMetadata.Builder().setTitle(t.item.optString("Title")).setArtist(t.item.optString("Artist"))
                        .setAlbumTitle(t.item.optString("Album")).build()
                    val media=MediaItem.Builder().setMediaId(t.id.toString()).setUri(t.site.origin+path+query).setMediaMetadata(metadata).build()
                    val source=ProgressiveMediaSource.Factory { AudioSource(t.site,path+query,{t.authorize()},renew={t.authorize(force=true)}) }
                        .createMediaSource(media)
                    player.setMediaSource(source,((seconds-t.offset)*1000).toLong())
                    if(t.item.optBoolean("Cover"))artwork(t,version)
                    player.prepare()
                    player.playWhenReady=wantedPlay && t.conflict==null && !stalePending(t)
                    nextSave=SystemClock.elapsedRealtime()+5000
                    changing=false
                    publish()
                }
            } catch (e:Exception) {
                handler.post {
                    if(generation!=version || track!==t)return@post
                    if(connectionFailure(e))rememberInterruption(t,seconds,wantedPlay,causeStatus(e)==401)
                    else {changing=false;failed(t,e)}
                }
            }
        }
    }

    private val covers=Executors.newSingleThreadExecutor()
    private fun artwork(t:Track,version:Int){
        covers.execute {
            val bytes=runCatching {
                check(t.site.cookie()==t.cookie)
                val c=t.site.connect("/api/audio/cover?id="+t.id,t.cookie)
                try {
                    check(c.responseCode==200 && c.contentLengthLong<=2L*1024*1024)
                    c.inputStream.use { stream->
                        val out=java.io.ByteArrayOutputStream();val buf=ByteArray(8192)
                        while(true){val n=stream.read(buf);if(n<0)break;require(out.size()+n<=2*1024*1024);out.write(buf,0,n)}
                        out.toByteArray()
                    }
                } finally {c.disconnect()}
            }.getOrNull() ?:return@execute
            handler.post {
                if(generation!=version || track!==t)return@post
                val current=player.currentMediaItem ?:return@post
                val meta=current.mediaMetadata.buildUpon().setArtworkData(bytes,MediaMetadata.PICTURE_TYPE_FRONT_COVER).build()
                player.replaceMediaItem(0,current.buildUpon().setMediaMetadata(meta).build())
            }
        }
    }
    private fun save(ended:Boolean=false) {
        val t=track ?: return
        if (!ready || t.duration<=0 || t.conflict!=null || stalePending(t) || changing) return
        val value=if (ended) t.duration else position(t)
        if (value==t.lastPosition && t.pending==null) return
        t.lastPosition=value
        val duration=t.duration
        io.execute {
            if (t.conflict!=null) return@execute
            try {
                fun write(body:JSONObject):Boolean {
                    val p=t.site.json("/api/audio/progress?sync=1&id="+t.id,body,t.authorize())
                    if (p.has("current")) {
                        val remote=p.getJSONObject("current")
                        t.conflict=remote
                        val saved=pendingStore.getString(t.storageKey,null)?.let(::JSONObject)
                        if(saved!=null && saved.optJSONObject("data")?.optString("MutationID")==body.optString("MutationID")){
                            pendingStore.edit().putString(t.storageKey,saved.put("conflict",remote).toString()).apply()
                        }
                        handler.post { if (track===t) { player.pause(); publish() } }
                        return false
                    }
                    pendingStore.edit().remove(t.storageKey).apply()
                    t.record=p
                    runCatching { OfflineShelf(applicationContext,t.site,t.reader).update("track-"+t.id,p) }
                    t.pending=null
                    return true
                }
                val previous=t.pending
                val body=if(previous!=null && previous.getDouble("Position")==value) previous else
                    JSONObject().put("ReaderKey",t.reader).put("Position",value).put("Duration",duration).put("Device","Android · "+android.os.Build.MODEL.take(28))
                        .put("BaseRevision",t.record.getLong("Revision")).put("MutationID",UUID.randomUUID().toString()).put("ContentVersion",t.record.getString("ContentVersion"))
                t.pending=body
                val prefs=getSharedPreferences("sites",MODE_PRIVATE)
                if(prefs.getString("reader",null)!=t.reader || prefs.getString("origin",null)!=t.site.origin) return@execute
                val entry=JSONObject().put("id",t.id).put("kind","track").put("title",t.item.optString("Title")).put("data",body)
                if(previous!=null && previous!==body) entry.put("parent",previous.getString("MutationID"))
                pendingStore.edit().putString(t.storageKey,entry.toString()).commit()
                // Offline writes stay queued until this reader can obtain a playback ticket.
                if (t.queue != null && t.site.cookie() == null) return@execute
                if(previous!=null && previous!==body) {
                    val latest=t.site.json("/api/progress?kind=track&id="+t.id,ticket=t.authorize())
                    if(latest.optString("MutationID")==previous.getString("MutationID")) {
                        t.record=latest;body.put("BaseRevision",latest.getLong("Revision"))
                    }
                }
                if(write(body)) handler.post { if(track===t) error="" }
            } catch (e:Exception) { failed(t,e) }
        }
    }

    private fun failed(t:Track,e:Exception) {
        handler.post {
            if (t!==track || interrupted?.track===t) return@post
            if (!t.local && (e is IllegalStateException || e is ResponseError && e.status in listOf(401,403,404))) {
                ready=false
                player.stop()
                error="登录已过期或曲目不可用，请重新登录"
            } else error=if (t.pending!=null) "进度待同步" else "连接失败，请重新选择曲目"
            publish()
        }
    }

    private fun onlineSlots(t:Track, ids:List<Long>) = t.site.json(
        "/api/audio?kind=music&view=tracks&ids="+ids.joinToString(","),ticket=t.authorize()).getJSONArray("items")

    private fun openSnapshot(t:Track, candidates:List<Int>) {
        val ids=t.onlineIds ?: return
        val version=++generation
        io.execute {
            try {
                for(page in candidates.chunked(100)) {
                    val result=onlineSlots(t,page.map{ids[it]})
                    for(i in page.indices) {
                        val item=result.optJSONObject(i) ?: continue
                        val id=item.getLong("ID")
                        if(id!=ids[page[i]])continue
                        val record=try {t.site.json("/api/progress?kind=track&id=$id",ticket=t.authorize())}
                            catch(e:ResponseError){if(e.status==404)continue;throw e}
                        val next=Track(t.site,item,t.filter,page[i],ids.size,t.reader,t.cookie,record,onlineIds=ids,snapshot=t.snapshot)
                        handler.post {if(generation==version && track===t)load(next,resumeAt(next),true)}
                        return@execute
                    }
                }
                handler.post {if(generation==version && track===t){error="队列中没有其他可播放曲目";publish()}}
            } catch(e:Exception) {failed(t,e)}
        }
    }

    private fun step(delta:Int, automatic:Boolean=false) {
        val t=track ?: return
        if (automatic && mode=="one") { load(t,0.0,true); return }
        var next=t.index+delta
        if (mode=="random" && t.total>1) next=(t.index+(1 until t.total).random())%t.total
        if (next !in 0 until t.total) {
            if (mode!="loop" && mode!="random") return
            next=(next+t.total)%t.total
        }
        if (!automatic) save()
        if(t.onlineIds!=null) {
            val indices=when(mode){
                "random" -> listOf(next)+(0 until t.total).filter{it!=next && it!=t.index}.shuffled()
                "loop" -> (0 until maxOf(1,t.total-1)).map{(next+if(delta<0)-it else it).mod(t.total)}
                else -> if(delta<0)(next downTo 0).toList() else (next until t.total).toList()
            }
            openSnapshot(t,indices)
            return
        }
        if(t.queue!=null) {
            val shelf=OfflineShelf(this,t.site,t.reader)
            val newTrack=localTrack(shelf,t.queue,next)
            if(newTrack!=null) load(newTrack,resumeAt(newTrack),true) else {error="该曲目已移除";publish()}
            return
        }
        val version=++generation
        io.execute {
            try {
                val result=t.site.json("/api/audio?kind=music&view=tracks&limit=1&offset=$next&"+t.filter,ticket=t.authorize())
                val item=result.getJSONArray("items").getJSONObject(0)
                val record=t.site.json("/api/progress?kind=track&id="+item.getLong("ID"),ticket=t.authorize())
                val newTrack=Track(t.site,item,t.filter,next,result.getInt("total"),t.reader,t.cookie,record)
                handler.post { if (version==generation) load(newTrack,resumeAt(newTrack),true) }
            } catch (e:Exception) { failed(t,e) }
        }
    }

    private fun command(d:JSONObject) {
        val t=track ?: return
        if (t.reader!=d.optString("reader")) return
        when(d.optString("action")) {
            "close" -> {
                save(); ready=false; track=null; interrupted=null; generation++; player.stop();LibraryWidget.refresh(this)
                finishWrites {
                    if(!ownsPending(t.site,t.reader,t.id)) {
                        val pending=pendingStore.getString(t.storageKey,null)
                        if(pending!=null)observer?.invoke(t.site.origin,JSONObject(pending).put("type","pendingAudio").toString())
                        observer?.invoke(t.site.origin,JSONObject().put("type","audioClosed").put("reader",t.reader).put("id",t.id).toString())
                    }
                    if(track==null)stopSelf()
                }
            }
            "flush" -> save()
            "pause" -> pausePlayback()
            "play", "retry" -> playPlayback()
            "queue" -> {
                val ids=t.queue ?: return
                val start=d.optInt("offset").coerceIn(0,ids.size)
                val count=d.optInt("limit",50).coerceIn(1,500)
                io.execute {
                    val shelf=OfflineShelf(this,t.site,t.reader)
                    val items=org.json.JSONArray()
                    for(i in start until minOf(ids.size,start+count)) {
                        val row=localTrack(shelf,ids,i)?.item ?: JSONObject().put("ID",ids[i]).put("Kind","music").put("Title","已移除")
                        items.put(row)
                    }
                    val event=JSONObject().put("type","localQueue").put("reader",t.reader).put("items",items).put("start",start).toString()
                    handler.post {if(track===t)observer?.invoke(t.site.origin,event)}
                }
            }
            "jump" -> {
                val target=d.optInt("index",-1)
                if(target !in 0 until t.total)return
                val ids=t.queue
                if(ids!=null){
                    val next=localTrack(OfflineShelf(this,t.site,t.reader),ids,target) ?: return
                    save();load(next,resumeAt(next),true)
                }else if(t.onlineIds!=null){save();openSnapshot(t,listOf(target))}
            }
            "step" -> step(d.optInt("delta",1))
            "seek" -> {
                val sec=d.optDouble("value",0.0).coerceIn(0.0,t.duration)
                val saved=interrupted
                if(saved!=null)load(t,sec,saved.resume,saved.output)
                else if (t.output=="direct") { player.seekTo((sec*1000).toLong()); save() }
                else load(t,sec,player.playWhenReady)
            }
            "mode" -> mode=d.optString("value")
            "rate" -> player.setPlaybackSpeed(d.optDouble("value",1.0).toFloat().coerceIn(0.5f,3f))
            "quality" -> if(t.queue==null) {
                quality=d.getString("value")
                load(t,interrupted?.seconds?:position(t),interrupted?.resume?:wantedPlay)
            }
            "sleep" -> sleepUntil=if (d.optInt("value")==0) 0 else SystemClock.elapsedRealtime()+60000L*d.getInt("value")
            "resolve" -> {
                val remote=t.conflict ?: return
                val keep=d.optBoolean("keep")
                val changed=versionConflict(t)
                if(changed && (keep || t.queue!=null))return
                t.record=remote; t.pending=null; t.conflict=null; t.lastPosition=-1.0
                pendingStore.edit().remove(t.storageKey).apply()
                if (keep) save() else {
                    io.execute { runCatching { OfflineShelf(applicationContext,t.site,t.reader).update("track-"+t.id,remote) } }
                    load(t,resumeAt(t),false)
                }
            }
        }
        publish()
    }
    private fun publish() {
        val t=track ?: return
        val listener=observer ?: return
        listener(t.site.origin,JSONObject().put("type","audioState").put("item",t.item).put("reader",t.reader)
            .put("index",t.index).put("total",t.total).put("filter",t.filter).put("snapshot",t.snapshot).put("position",interrupted?.takeIf{it.track===t}?.seconds?:position(t))
            .put("duration",t.duration).put("playing",player.isPlaying).put("output",t.output)
            .put("local",t.local).put("offlineQueue",t.queue!=null).put("rate",player.playbackParameters.speed.toDouble()).put("mode",mode)
            .put("pending",t.pending!=null).put("retryAvailable",interrupted!=null).put("error",error).put("conflict",t.conflict)
            .put("conflictVersionChanged",versionConflict(t))
            .put("sleeping",sleepUntil>0).toString())
    }
    private val tick=object:Runnable {
        override fun run() {
            val now=SystemClock.elapsedRealtime()
            if (sleepUntil in 1..now) {sleepUntil=0;pausePlayback()}
            if (now>=nextSave) {
                if (player.isPlaying || track?.pending!=null) save()
                nextSave=now+5000
            }
            publish()
            handler.postDelayed(this,750)
        }
    }
    override fun onDestroy() {
        generation++
        handler.removeCallbacksAndMessages(null)
        if(callbackRegistered)runCatching {connectivity.unregisterNetworkCallback(network)}
        save()
        ready=false
        track=null
        service=null
        LibraryWidget.refresh(this)
        session.release()
        player.release()
        covers.shutdownNow();io.shutdown()
        super.onDestroy()
    }
}
