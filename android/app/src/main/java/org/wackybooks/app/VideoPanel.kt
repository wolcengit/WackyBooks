package org.wackybooks.app

import android.app.Activity
import android.app.AlertDialog
import android.app.PictureInPictureParams
import android.content.Intent
import android.graphics.Color
import android.media.AudioManager
import android.net.Uri
import android.provider.Settings
import android.view.*
import android.widget.*
import androidx.media3.common.*
import androidx.media3.common.text.CueGroup
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.source.*
import org.json.JSONObject
import kotlin.math.abs

/** The web reader keeps its original progress visit while Media3 owns the surface. */
@androidx.media3.common.util.UnstableApi
class VideoPanel(private val host:Activity, private val site:Site, private val input:JSONObject,
                 private val shelf:OfflineShelf?, private val report:(JSONObject)->Unit, private val exit:()->Unit):FrameLayout(host) {
    private val id=input.getLong("id")
    private val player=ExoPlayer.Builder(host).build()
    private val surface=SurfaceView(host)
    private val controls=LinearLayout(host)
    private val tools=LinearLayout(host)
    private val subtitle=TextView(host)
    private val seek=SeekBar(host)
    private val time=TextView(host)
    private val sound=host.getSystemService(AudioManager::class.java)
    private val oldBrightness=host.window.attributes.screenBrightness
    private var locked=false
    private var opened=false
    private var seekRequested=false
    private var dragging=false
    private var released=false
    private var aspect=16f/9f
    private var ticks=0
    private var mode=if(shelf==null)input.optString("mode").takeIf { it in listOf("remux","audio","1") }.orEmpty() else ""
    private var offset=0L
    private var nextPosition=input.optLong("position").coerceAtLeast(0)*1000
    private val fullDuration=(input.optDouble("duration",0.0)*1000).toLong()
    private val durationMs get()=if(mode.isNotEmpty() && fullDuration>0)fullDuration else if(player.duration>0)player.duration+offset else 0L
    private val positionMs get()=player.currentPosition.coerceAtLeast(0)+offset
    private fun jump(ms:Long){
        if(mode.isEmpty()){
            seekRequested=true
            player.seekTo(ms)
        } else {
            val resume=player.playWhenReady
            announce();opened=false;nextPosition=ms;play(resume)
            seekRequested=true
        }
    }
    private var presentation:android.app.Presentation?=null
    private var remote:CastSession?=null
    private fun wireless(){
        if(remote!=null)return
        presentation?.dismiss();player.pause();announce()
        val format=shelf?.entry("book-$id")?.optString("format") ?: input.optString("format","mp4")
        val start=positionMs
        val session=CastSession(host,site,id,shelf,format,{ms,total->
            val duration=if(total>0)total else durationMs
            if(duration>0)report(JSONObject().put("type","videoState").put("id",id).put("position",ms/1000).put("progress",(ms*100/duration).coerceIn(0,99)))
        },{last->
            remote=null
            if(!released && last!=start){opened=false;jump(last);player.pause()}
        })
        remote=session;session.search(start)
    }
    private fun cast(){
        val displays=host.getSystemService(android.hardware.display.DisplayManager::class.java)
            .getDisplays(android.hardware.display.DisplayManager.DISPLAY_CATEGORY_PRESENTATION)
        val entries=displays.map {it.name}.toMutableList();entries.add("搜索 DLNA 电视");entries.add("连接系统无线显示器")
        if(presentation!=null)entries.add("停止投屏")
        AlertDialog.Builder(host).setTitle("选择显示设备").setItems(entries.toTypedArray()){_,index->
            if(index==displays.size){wireless();return@setItems}
            if(index==displays.size+1){runCatching{host.startActivity(Intent(Settings.ACTION_CAST_SETTINGS))}.onFailure {toast("设备不支持系统投屏")};return@setItems}
            presentation?.dismiss()
            if(index>=displays.size)return@setItems
            runCatching {
                val second=android.app.Presentation(host,displays[index]);val output=SurfaceView(second.context)
                second.setContentView(output);second.setOnDismissListener {if(!released && presentation===second){presentation=null;player.setVideoSurfaceView(surface)}}
                second.show();presentation=second;player.setVideoSurfaceView(output)
            }.onFailure{toast("无法连接显示设备")}
        }.show()
    }
    private fun dp(n:Int)=(n*resources.displayMetrics.density).toInt()
    private fun label(value:Long)="%d:%02d".format(value/60000,value/1000%60)
    private fun button(parent:LinearLayout,name:String,action:()->Unit):Button {
        val b=Button(host).apply { text=name;textSize=13f;minWidth=0;minimumWidth=0;setPadding(dp(9),0,dp(9),0);setOnClickListener {action()} }
        parent.addView(b,-2,dp(44));return b
    }
    private val toggle=button(controls,"暂停"){if(player.isPlaying)player.pause() else {if(player.playbackState==Player.STATE_ENDED)jump(0);player.play()}}
    private val lockButton=button(tools,"锁定"){lock(!locked)}
    private fun lock(value:Boolean){
        locked=value;lockButton.text=if(value)"解锁" else "锁定"
        for(i in 1 until tools.childCount)tools.getChildAt(i).visibility=if(value)GONE else VISIBLE
        controls.visibility=if(value)GONE else VISIBLE
    }
    private fun resize(){
        if(width==0||height==0)return
        val w=minOf(width,(height*aspect).toInt())
        surface.layoutParams=LayoutParams(w,(w/aspect).toInt(),Gravity.CENTER)
    }
    override fun onSizeChanged(w:Int,h:Int,oldw:Int,oldh:Int){super.onSizeChanged(w,h,oldw,oldh);resize()}
    private fun tracks(){
        val choices=mutableListOf<Pair<String,()->Unit>>()
        for(size in listOf(16,20,26))choices.add("字幕字号 · $size" to {subtitle.textSize=size.toFloat()})
        choices.add("关闭字幕" to {player.trackSelectionParameters=player.trackSelectionParameters.buildUpon().setTrackTypeDisabled(C.TRACK_TYPE_TEXT,true).build()})
        for(g in player.currentTracks.groups) if(g.type==C.TRACK_TYPE_AUDIO || g.type==C.TRACK_TYPE_TEXT) {
            for(i in 0 until g.length) if(g.isTrackSupported(i)) {
                val f=g.getTrackFormat(i)
                val name=(if(g.type==C.TRACK_TYPE_AUDIO) "音轨" else "字幕")+" · "+(f.label ?: f.language ?: "轨道 "+choices.size)
                choices.add(name to {
                    player.trackSelectionParameters=player.trackSelectionParameters.buildUpon().setTrackTypeDisabled(g.type,false)
                        .setOverrideForType(TrackSelectionOverride(g.mediaTrackGroup,i)).build()
                })
            }
        }
        AlertDialog.Builder(host).setTitle("音轨与字幕").setItems(choices.map {it.first}.toTypedArray()){_,i->choices[i].second()}.show()
    }
    private fun announce(closed:Boolean=false){
        if(released)return
        val event=JSONObject().put("type","videoState").put("id",id).put("closed",closed)
        if(opened && remote==null){
            val percent=if(player.playbackState==Player.STATE_ENDED)100 else if(durationMs>0)(positionMs*100/durationMs).toInt().coerceIn(0,99) else JSONObject.NULL
            event.put("position",positionMs/1000).put("progress",percent)
        } else if(!closed)return
        report(event)
    }
    private val tick=object:Runnable {
        override fun run(){
            if(released)return
            val duration=durationMs
            if(!dragging){seek.max=(duration/1000).toInt();seek.progress=(positionMs/1000).toInt()}
            time.text=label(positionMs)+" / "+label(duration)
            if(player.isPlaying && ++ticks%5==0)announce()
            postDelayed(this,1000)
        }
    }
    init {
        setBackgroundColor(Color.BLACK);isClickable=true;keepScreenOn=true
        addView(surface,LayoutParams(-1,-1,Gravity.CENTER));player.setVideoSurfaceView(surface)
        subtitle.setTextColor(Color.WHITE);subtitle.textSize=19f;subtitle.gravity=Gravity.CENTER;subtitle.setShadowLayer(5f,2f,2f,Color.BLACK)
        addView(subtitle,LayoutParams(-1,-2,Gravity.BOTTOM).apply {bottomMargin=dp(64)})
        for(bar in listOf(tools,controls)){bar.gravity=Gravity.CENTER;bar.setBackgroundColor(0x88000000.toInt())}
        controls.addView(seek,LinearLayout.LayoutParams(0,-2,1f));time.setTextColor(Color.WHITE);controls.addView(time);button(controls,"退出",exit)
        addView(controls,LayoutParams(-1,-2,Gravity.BOTTOM))
        button(tools,"音轨/字幕",::tracks)
        button(tools,"小窗"){if(!runCatching {host.enterPictureInPictureMode(PictureInPictureParams.Builder().build())}.getOrDefault(false))toast("本机无法使用画中画")}
        button(tools,"投屏",::cast)
        addView(tools,LayoutParams(-1,-2,Gravity.TOP))
        seek.setOnSeekBarChangeListener(object:SeekBar.OnSeekBarChangeListener {
            override fun onProgressChanged(bar:SeekBar,v:Int,user:Boolean) {
                if(user){time.text=label(v*1000L);if(!dragging)jump(v*1000L)}
            }
            override fun onStartTrackingTouch(bar:SeekBar){dragging=true}
            override fun onStopTrackingTouch(bar:SeekBar){dragging=false;jump(bar.progress*1000L)}
        })
        player.setAudioAttributes(AudioAttributes.DEFAULT,true);player.setHandleAudioBecomingNoisy(true)
        player.addListener(object:Player.Listener {
            override fun onVideoSizeChanged(size:VideoSize){if(size.height>0 && size.width>0){aspect=size.width*size.pixelWidthHeightRatio/size.height;resize()}}
            override fun onCues(cues:CueGroup){subtitle.text=cues.cues.mapNotNull{it.text}.joinToString("\n")}
            override fun onPositionDiscontinuity(old:Player.PositionInfo,new:Player.PositionInfo,reason:Int){
                if(reason==Player.DISCONTINUITY_REASON_SEEK && seekRequested && mode.isEmpty()){
                    seekRequested=false;opened=true;announce()
                }
            }
            override fun onPlaybackStateChanged(state:Int){
                if(state==Player.STATE_READY && seekRequested && mode.isNotEmpty()){
                    seekRequested=false;opened=true;announce()
                }
                if(state==Player.STATE_ENDED)announce()
            }
            override fun onIsPlayingChanged(value:Boolean){if(value)opened=true else announce();toggle.text=if(value)"暂停" else "播放";keepScreenOn=value}
            override fun onPlayerError(error:PlaybackException){
                if(opened)nextPosition=positionMs
                post {
                    if(released)return@post
                    if(shelf==null && mode!="1"){
                        mode="1";opened=false;toast("已切换至兼容播放")
                        if(runCatching {play()}.isSuccess)return@post
                    }
                    exit()
                    if(shelf==null)report(JSONObject().put("type","videoState").put("id",id).put("fallback",true).put("error","正在切换网页兼容播放"))
                    else report(JSONObject().put("type","videoState").put("id",id).put("closed",true)
                        .put("offlineFailure",true).put("error","原生播放器无法打开当前离线副本"))
                }
            }
        })
        post(tick)
    }
    fun play(autoplay:Boolean=true){
        seekRequested=false
        val key="book-$id"
        val media=if(shelf!=null){
            val file=requireNotNull(shelf.file(key));require(shelf.entry(key)?.optBoolean("media")==true)
            val item=MediaItem.Builder().setUri(Uri.fromFile(file))
            val sub=shelf.subtitle(key)
            val configs=mutableListOf<MediaItem.SubtitleConfiguration>()
            if(sub.isFile)configs.add(subConfig(Uri.fromFile(sub)))
            val tracks=shelf.entry(key)?.optJSONArray("subtitles")
            if(tracks!=null)for(i in 0 until tracks.length()) {
                val t=tracks.getJSONObject(i);val f=shelf.subtitle(key,t.getInt("index"))
                if(f.isFile)configs.add(MediaItem.SubtitleConfiguration.Builder(Uri.fromFile(f)).setLabel(t.optString("label")).setMimeType(MimeTypes.TEXT_VTT).build())
            }
            item.setSubtitleConfigurations(configs)
            ShelfSource.factory(shelf,key).createMediaSource(item.build())
        } else {
            val cookie=requireNotNull(site.cookie())
            offset=if(mode.isNotEmpty())(nextPosition/1000)*1000 else 0L
            val path=buildString {
                append("/api/book/$id/file")
                if(mode.isNotEmpty()){
                    append("?compat=$mode&start="+offset/1000)
                    fun param(key:String){val value=input.optString(key);if(value.isNotBlank())append("&$key="+Uri.encode(value))}
                    param("audio")
                    if(mode=="1"){param("tone");param("bitmap");param("delay")}
                }
            }
            fun source(path:String)=AudioSource(site,path,{cookie},true)
            val video=ProgressiveMediaSource.Factory {source(path)}.createMediaSource(MediaItem.fromUri(site.origin+path))
            val sub=input.optString("subtitle")
            if(sub.isEmpty())video else {
                val shift=(input.optDouble("delay",0.0)*1000).toLong().coerceIn(-60000,60000)-offset
                val url="/api/book/$id/subtitle?track="+Uri.encode(sub)+"&shiftMs="+shift
                val text=SingleSampleMediaSource.Factory {source(url)}.createMediaSource(subConfig(Uri.parse(site.origin+url)),C.TIME_UNSET)
                MergingMediaSource(video,text)
            }
        }
        player.setMediaSource(media)
        if(mode.isEmpty())player.seekTo(nextPosition);player.playWhenReady=autoplay;player.prepare()
    }
    private fun subConfig(uri:Uri)=MediaItem.SubtitleConfiguration.Builder(uri).setMimeType(MimeTypes.TEXT_VTT).setSelectionFlags(C.SELECTION_FLAG_DEFAULT).build()
    private fun toast(msg:String)=Toast.makeText(host,msg,Toast.LENGTH_LONG).show()
    private var x=0f;private var y=0f;private var start=0L;private var volume=0;private var brightness=0f
    @android.annotation.SuppressLint("ClickableViewAccessibility")
    override fun onTouchEvent(event:MotionEvent):Boolean {
        if(locked)return true
        val dx=event.x-x;val dy=y-event.y
        when(event.actionMasked){
            MotionEvent.ACTION_DOWN->{x=event.x;y=event.y;start=positionMs;volume=sound.getStreamVolume(AudioManager.STREAM_MUSIC);brightness=host.window.attributes.screenBrightness.takeIf{it>=0}?:0.5f}
            MotionEvent.ACTION_MOVE->if(abs(dy)>dp(20)&&abs(dy)>abs(dx)){
                if(x<width/2)host.window.attributes=host.window.attributes.apply {screenBrightness=(brightness+dy/height).coerceIn(.03f,1f)}
                else {val max=sound.getStreamMaxVolume(AudioManager.STREAM_MUSIC);sound.setStreamVolume(AudioManager.STREAM_MUSIC,(volume+dy*max/height).toInt().coerceIn(0,max),AudioManager.FLAG_SHOW_UI)}
            }
            MotionEvent.ACTION_UP->if(abs(dx)>dp(28)&&abs(dx)>abs(dy))jump((start+dx*120000/width).toLong().coerceIn(0,durationMs))
                else if(abs(dy)<dp(12)) {val visible=controls.visibility!=VISIBLE;pip(!visible)}
        }
        return true
    }
    fun pip(value:Boolean){controls.visibility=if(value||locked)GONE else VISIBLE;tools.visibility=if(value)GONE else VISIBLE}
    fun checkpoint(){announce()}
    fun pause(){player.pause();announce()}
    fun close(){if(released)return;announce(true);released=true;remote?.close();presentation?.dismiss();removeCallbacks(tick);player.release();host.window.attributes=host.window.attributes.apply{screenBrightness=oldBrightness}}
}
