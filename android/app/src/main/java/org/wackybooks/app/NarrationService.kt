package org.wackybooks.app

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.media.AudioAttributes
import android.media.AudioFocusRequest
import android.media.AudioManager
import android.media.MediaMetadata
import android.media.session.MediaSession
import android.media.session.PlaybackState
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.speech.tts.TextToSpeech
import android.speech.tts.UtteranceProgressListener
import android.util.Base64
import org.json.JSONObject
import java.security.MessageDigest
import java.util.UUID

/** Reads a bounded queue prepared by the reader. The queue never depends on a live WebView. */
internal class NarrationService:Service() {
    private data class Cursor(val index:Int,val offset:Int,val fingerprint:String) {
        fun json()=JSONObject().put("index",index).put("offset",offset).put("fingerprint",fingerprint)
        companion object {
            fun parse(data:JSONObject):Cursor=Cursor(data.getInt("index"),data.getInt("offset"),data.getString("fingerprint"))
                .also {require(it.index in 0..100000 && it.offset in 0..100000000 && it.fingerprint.length in 1..32)}
        }
    }
    private data class Paragraph(val text:String,val cursor:Cursor)
    private data class Queue(val site:Site,val reader:String,val key:String,val version:String,val rate:Float,
                             val parts:List<Paragraph>,val tail:Cursor?)
    companion object {
        private const val channel="reading-aloud"
        private const val notificationId=189
        private var pending:Pair<String,Queue>?=null
        private fun hash(value:String)=MessageDigest.getInstance("SHA-256").digest(value.toByteArray(Charsets.UTF_8))
            .joinToString(""){"%02x".format(it)}
        private fun owner(origin:String,reader:String)="$reader:${hash(origin)}:"
        private fun storageId(origin:String,reader:String,key:String)=owner(origin,reader)+hash(key)
        private fun prefs(context:Context)=context.getSharedPreferences("narration",0)
        fun bookmark(context:Context,site:Site,reader:String,key:String,version:String):JSONObject? = runCatching {
            require(key.length in 1..220 && version.length in 1..250)
            val id=storageId(site.origin,reader,key)
            val value=prefs(context).getString(id,null) ?:return null
            JSONObject(OfflineVault.decrypt("narration:$id",Base64.decode(value,Base64.NO_WRAP)).toString(Charsets.UTF_8))
                .takeIf {it.optString("version")==version}
        }.getOrNull()
        fun forget(context:Context,site:Site,reader:String){
            val prefs=prefs(context)
            prefs.edit().apply {prefs.all.keys.filter {it.startsWith(owner(site.origin,reader))}.forEach {remove(it)}}.apply()
        }
        fun submit(context:Context,site:Site,reader:String,message:JSONObject){
            check(DownloadService.active(context,site,reader))
            val key=message.getString("key").also {require(it.length in 1..220)}
            val version=message.getString("version").also {require(it.length in 1..250)}
            val parts=message.getJSONArray("parts")
            require(parts.length() in 1..350)
            val paragraphs=(0 until parts.length()).map { index->
                val part=parts.getJSONObject(index)
                Paragraph(part.getString("text").also {require(it.isNotBlank() && it.length<=1400)},Cursor.parse(part))
            }
            require(paragraphs.sumOf {it.text.length}<=80000)
            val rate=message.optDouble("rate",1.0).let {if(it.isFinite())it.toFloat().coerceIn(.5f,2f) else 1f}
            val id=UUID.randomUUID().toString()
            pending=id to Queue(site,reader,key,version,rate,paragraphs,message.optJSONObject("tail")?.let(Cursor::parse))
            try {context.startForegroundService(Intent(context,NarrationService::class.java).putExtra("queue",id))}
            catch(e:Exception){pending=null;throw e}
        }
    }
    private val handler=Handler(Looper.getMainLooper())
    private val audio by lazy {getSystemService(AudioManager::class.java)}
    private val notifications by lazy {getSystemService(NotificationManager::class.java)}
    private val attributes=AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_MEDIA)
        .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH).build()
    private val focus by lazy {
        AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN).setAudioAttributes(attributes)
            .setWillPauseWhenDucked(true).setOnAudioFocusChangeListener({event->if(event<0)pause()},handler).build()
    }
    private lateinit var session:MediaSession
    private var engine:TextToSpeech?=null
    private var ready=false
    private var unavailable=false
    private var current:Queue?=null
    private var position=0
    private var playing=false
    private var utterance:String?=null
    private val timeout=Runnable {stopSelf()}

    override fun onCreate(){
        super.onCreate()
        notifications.createNotificationChannel(NotificationChannel(channel,"后台朗读",NotificationManager.IMPORTANCE_LOW))
        session=MediaSession(this,"WackyBooks narration")
        session.setMetadata(MediaMetadata.Builder().putString(MediaMetadata.METADATA_KEY_TITLE,"WackyBooks · 后台朗读").build())
        session.setSessionActivity(PendingIntent.getActivity(this,notificationId,Intent(this,MainActivity::class.java),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE))
        session.setCallback(object:MediaSession.Callback(){
            override fun onPlay()=play()
            override fun onPause()=pause()
            override fun onStop(){stopSelf()}
        },handler)
        session.isActive=true
        engine=TextToSpeech(applicationContext){status->
            handler.post {
                if(status!=TextToSpeech.SUCCESS){
                    unavailable=true
                    if(current!=null)failure()
                    return@post
                }
                ready=true
                engine?.setAudioAttributes(attributes)
                engine?.setOnUtteranceProgressListener(object:UtteranceProgressListener(){
                    override fun onStart(id:String?)=Unit
                    override fun onDone(id:String?) {handler.post{completed(id)}}
                    @Deprecated("Legacy TTS callback")
                    override fun onError(id:String?) {handler.post{if(id!=null && id==utterance)failure()}}
                })
                if(playing)speak()
            }
        }
    }

    override fun onStartCommand(intent:Intent?,flags:Int,startId:Int):Int {
        val replacement=pending?.takeIf {it.first==intent?.getStringExtra("queue")}?.second
        if(replacement!=null){
            pending=null
            if(!DownloadService.active(this,replacement.site,replacement.reader)){stopSelf();return START_NOT_STICKY}
            utterance=null;engine?.stop()
            current=replacement;position=0;playing=false
            session.playbackState()
            startForeground(notificationId,notification())
            checkpoint(replacement,replacement.parts[0].cursor)
            play()
        } else when(intent?.action){
            "play"->play()
            "pause"->pause()
            "stop"->stopSelf()
            else->if(current==null)stopSelf()
        }
        return START_NOT_STICKY
    }
    private fun play(){
        val q=current ?:return
        if(!DownloadService.active(this,q.site,q.reader)){stopSelf();return}
        if(playing)return
        if(unavailable){failure();return}
        if(audio.requestAudioFocus(focus)!=AudioManager.AUDIOFOCUS_REQUEST_GRANTED){
            pause();return
        }
        handler.removeCallbacks(timeout)
        playing=true;publish()
        if(ready)speak()
        else handler.postDelayed(timeout,20000)
    }
    private fun pause(){
        if(current==null)return
        playing=false;utterance=null
        engine?.stop();audio.abandonAudioFocusRequest(focus)
        handler.removeCallbacks(timeout)
        handler.postDelayed(timeout,15*60*1000L)
        publish()
    }
    private fun speak(){
        val q=current ?:return
        if(!playing || !DownloadService.active(this,q.site,q.reader)){stopSelf();return}
        handler.removeCallbacks(timeout)
        val part=q.parts[position]
        val e=engine ?:return
        e.setSpeechRate(q.rate)
        val id=UUID.randomUUID().toString()
        utterance=id
        if(e.speak(part.text,TextToSpeech.QUEUE_FLUSH,null,id)==TextToSpeech.ERROR)failure()
    }
    private fun completed(id:String?){
        if(id==null || id!=utterance || !playing)return
        utterance=null
        val q=current ?:return
        if(!DownloadService.active(this,q.site,q.reader)){stopSelf();return}
        position++
        checkpoint(q,q.parts.getOrNull(position)?.cursor ?:q.tail)
        if(position>=q.parts.size)stopSelf() else speak()
    }
    private fun checkpoint(q:Queue,cursor:Cursor?){
        val id=storageId(q.site.origin,q.reader,q.key)
        runCatching {
            val edit=prefs(this).edit()
            if(cursor==null)edit.remove(id) else {
                val bytes=cursor.json().put("version",q.version).toString().toByteArray(Charsets.UTF_8)
                edit.putString(id,Base64.encodeToString(OfflineVault.encrypt("narration:$id",bytes),Base64.NO_WRAP))
            }
            edit.apply()
        }
    }
    private fun failure(){
        android.widget.Toast.makeText(this,"后台朗读失败，请检查系统语音包",android.widget.Toast.LENGTH_LONG).show()
        stopSelf()
    }
    private fun MediaSession.playbackState() {
        setPlaybackState(PlaybackState.Builder().setActions(PlaybackState.ACTION_PLAY or PlaybackState.ACTION_PAUSE or
            PlaybackState.ACTION_PLAY_PAUSE or PlaybackState.ACTION_STOP)
            .setState(if(playing)PlaybackState.STATE_PLAYING else PlaybackState.STATE_PAUSED,
                PlaybackState.PLAYBACK_POSITION_UNKNOWN,if(playing)1f else 0f).build())
    }
    private fun notification():Notification {
        fun command(action:String,code:Int)=PendingIntent.getService(this,code,Intent(this,NarrationService::class.java).setAction(action),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        return Notification.Builder(this,channel).setSmallIcon(R.drawable.book).setContentTitle("WackyBooks · 后台朗读")
            .setContentText(if(playing)"正在朗读" else "已暂停").setContentIntent(session.controller.sessionActivity)
            .setStyle(Notification.MediaStyle().setMediaSession(session.sessionToken).setShowActionsInCompactView(0,1))
            .setOngoing(playing).setOnlyAlertOnce(true).setVisibility(Notification.VISIBILITY_PUBLIC)
            .addAction(Notification.Action.Builder(if(playing)android.R.drawable.ic_media_pause else android.R.drawable.ic_media_play,
                if(playing)"暂停" else "继续",command(if(playing)"pause" else "play",190)).build())
            .addAction(Notification.Action.Builder(android.R.drawable.ic_menu_close_clear_cancel,"停止",command("stop",191)).build()).build()
    }
    private fun publish(){session.playbackState();notifications.notify(notificationId,notification())}
    override fun onBind(intent:Intent?):IBinder?=null
    override fun onDestroy(){
        current=null;handler.removeCallbacksAndMessages(null);utterance=null
        engine?.stop();engine?.shutdown();engine=null;audio.abandonAudioFocusRequest(focus)
        session.release();stopForeground(STOP_FOREGROUND_REMOVE)
        super.onDestroy()
    }
}
