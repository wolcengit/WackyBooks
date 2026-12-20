package org.wackybooks.app

import android.app.Activity
import android.app.AlertDialog
import android.widget.Toast
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit

/** Only runs while the native video panel is open. */
internal class CastSession(private val host:Activity,private val site:Site,private val id:Long,
    private val shelf:OfflineShelf?,private val format:String,private val progress:(Long,Long)->Unit,
    private val ended:(Long)->Unit,private val captions:((Long)->ByteArray?)?=null,
    private val transcode:CastTranscode?=null) {
    private val worker=Executors.newSingleThreadScheduledExecutor()
    @Volatile private var closed=false
    private var device:Dlna.Device?=null
    @Volatile private var relay:CastRelay?=null
    @Volatile private var position=0L
    private var failures=0
    private var dialog:AlertDialog?=null
    private fun toast(message:String)=Toast.makeText(host,message,Toast.LENGTH_LONG).show()
    private fun ui(block:()->Unit)=host.runOnUiThread {if(!closed && !host.isDestroyed && !host.isFinishing)block()}
    private fun action(name:String,args:String="")=Dlna.action(requireNotNull(device),name,args)
    private fun seek(ms:Long)=action("Seek","<Unit>REL_TIME</Unit><Target>"+Dlna.time(ms)+"</Target>")
    private fun current():Map<String,String>{
        val info=action("GetPositionInfo")
        val uri=info["TrackURI"].orEmpty()
        check(uri.isBlank() || uri==relay?.url)
        return info
    }
    private fun stop(){
        if(closed)return
        val last=position;close();ended(last)
    }
    fun search(start:Long){
        position=start
        dialog=AlertDialog.Builder(host).setTitle("DLNA 投屏").setMessage("正在查找同一局域网的电视…").setNegativeButton("取消"){_,_->stop()}.setOnCancelListener{stop()}.show()
        worker.execute {
            val found=runCatching {Dlna.discover()}.getOrDefault(emptyList())
            ui {
                dialog?.dismiss()
                if(found.isEmpty()){toast("未找到 DLNA 设备，请检查电视投屏设置和局域网连接");stop();return@ui}
                val names=found.map {it.label+" · "+it.address.hostAddress}
                dialog=AlertDialog.Builder(host).setTitle("选择受信任的电视").setItems(names.toTypedArray()){_,i->
                    val choices=AlertDialog.Builder(host).setTitle(names[i])
                        .setMessage(if(transcode==null)"将通过局域网明文传输视频。电视需支持该格式。请保持播放页打开，退出后停止共享。"
                            else "服务器实时转码为兼容 MP4，局域网明文投送。兼容模式不支持快进或后退。退出播放页即停止。")
                        .setPositiveButton("仅投送视频"){_,_->connect(found[i],false)}
                        .setNegativeButton("取消"){_,_->stop()}.setOnCancelListener{stop()}
                    if(captions!=null)choices.setNeutralButton("投送视频及字幕"){_,_->connect(found[i],true)}
                    dialog=choices.show()
                }.setOnCancelListener{stop()}.show()
            }
        }
    }
    private fun connect(selected:Dlna.Device,withSubtitles:Boolean){
        toast("正在连接电视…")
        worker.execute {
            try {
                val text=if(withSubtitles)runCatching {captions?.invoke(transcode?.offset ?:0L)}.getOrNull() else null
                if(withSubtitles && text==null)ui {toast("当前字幕无法投送，将继续播放视频")}
                val source=CastRelay(selected.address,site,id,shelf,format,text,transcode);relay=source
                if(closed){source.close();return@execute}
                device=selected
                try {action("SetAVTransportURI",source.transportArguments())}
                catch(e:Exception) {
                    if(text==null || closed)throw e
                    action("SetAVTransportURI",source.transportArguments(false))
                    ui {toast("电视未接受字幕信息，将继续播放视频")}
                }
                if(closed)return@execute
                action("Play","<Speed>1</Speed>")
                if(transcode==null && position>0)runCatching {seek(position)}.onFailure {ui {toast("电视不支持跳转，将从头播放")}}
                ui {controls()}
                worker.scheduleWithFixedDelay(::poll,1,3,TimeUnit.SECONDS)
            }catch(_:Exception){ui {toast("投屏失败，请检查电视支持的格式或使用系统投屏");stop()}}
        }
    }
    private fun poll(){
        if(closed)return
        try{
            val info=current()
            val relative=Dlna.millis(info["RelTime"])
            val next=relative?.let {transcode?.position(it) ?:it}
            val duration=(Dlna.millis(info["TrackDuration"]) ?:0).let {if(it>0)transcode?.position(it) ?:it else 0L}
            val state=action("GetTransportInfo")["CurrentTransportState"]
            if(state=="STOPPED"||state=="NO_MEDIA_PRESENT"){ui {stop()};return}
            if(next!=null && state!="TRANSITIONING"){
                position=next;ui {progress(next,duration);dialog?.setTitle("投屏中 · "+Dlna.time(next))}
            }
            failures=0
        }catch(_:Exception){if(++failures>=3)ui {toast("电视连接中断");stop()}}
    }
    private fun controls(){
        val labels=mutableListOf("暂停","继续播放")
        if(transcode==null)labels.addAll(listOf("后退 30 秒","快进 30 秒"))
        labels.add("停止投屏，返回本机")
        dialog=AlertDialog.Builder(host).setTitle("投屏中 · "+Dlna.time(position)).setItems(labels.toTypedArray(),null).setOnCancelListener{stop()}.show()
        dialog?.listView?.setOnItemClickListener {_,_,i,_->
            if(i==labels.lastIndex)stop() else worker.execute {
                runCatching {
                    current()
                    when(i){0->action("Pause");1->action("Play","<Speed>1</Speed>");else->seek((position+if(i==2)-30000 else 30000).coerceAtLeast(0))}
                    poll()
                }.onFailure {ui {toast("电视未接受本次操作")}}
            }
        }
    }
    fun close(){
        if(closed)return
        closed=true;dialog?.dismiss();relay?.close()
        worker.execute {runCatching {if(device!=null && current()["TrackURI"]==relay?.url)action("Stop")}}
        worker.shutdown()
    }
}
