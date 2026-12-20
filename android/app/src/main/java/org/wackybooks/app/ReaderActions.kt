package org.wackybooks.app

import android.app.Activity
import android.content.Intent
import android.speech.tts.TextToSpeech
import android.widget.Toast
import org.json.JSONObject
import java.util.concurrent.Executor

/** User-initiated document exports use the system picker, never a page-supplied path. */
class ReaderActions(private val host:Activity, private val worker:Executor,private val finished:(String,Boolean)->Unit) {
    private var speech:TextToSpeech?=null
    private var active:String?=null
    private fun complete(id:String?,ok:Boolean){
        host.runOnUiThread {if(id!=null && active==id){active=null;finished(id,ok)}}
    }
    private var ready=false
    private var pending:JSONObject?=null
    private var exporting:String?=null
    private fun message(s:String)=Toast.makeText(host,s,Toast.LENGTH_SHORT).show()
    fun speak(data:JSONObject){
        stop()
        if(data.optString("text").isBlank())return
        active=data.optString("token").takeIf {it.matches(Regex("[0-9-]{4,64}"))}
        pending=data
        if(ready){play();return}
        if(speech!=null)return
        speech=TextToSpeech(host.applicationContext){ status->host.runOnUiThread {
            if(host.isDestroyed)return@runOnUiThread
            ready=status==TextToSpeech.SUCCESS
            if(ready){
                speech?.setOnUtteranceProgressListener(object:android.speech.tts.UtteranceProgressListener(){
                    override fun onStart(id:String?)=Unit
                    override fun onDone(id:String?)=complete(id,true)
                    @Deprecated("Legacy TTS callback")
                    override fun onError(id:String?)=complete(id,false)
                })
                play()
            } else {complete(active,false);speech?.shutdown();speech=null;message("请安装或启用系统文字转语音引擎")}
        }}
    }
    private fun play(){
        val data=pending ?: return
        pending=null
        val engine=speech ?: return
        engine.setSpeechRate(data.optDouble("rate",1.0).toFloat().coerceIn(.5f,2f))
        val chunks=data.optString("text").take(60000).chunked(1500)
        for((index,chunk) in chunks.withIndex()){
            val id=if(index==chunks.lastIndex)active ?: "wb-$index" else "wb-$index"
            if(engine.speak(chunk,TextToSpeech.QUEUE_ADD,null,id)==TextToSpeech.ERROR){complete(active,false);message("朗读失败，请检查系统语音包");break}
        }
    }
    fun stop(){active=null;pending=null;speech?.stop()}
    fun destroy(){stop();speech?.shutdown();speech=null;exporting=null}
    fun export(data:JSONObject){
        val text=data.optString("text")
        val name=data.optString("name").replace('/','_').replace('\\','_').takeLast(150)
        val limit=if(name=="WackyBooks-records.encrypted.json")6700000 else 5000000
        if(text.isEmpty() || text.length>limit)return message("内容为空或超过导出上限")
        val type=when(name.substringAfterLast('.')){"md"->"text/markdown";"json"->"application/json";"txt"->"text/plain";else->return}
        exporting=text
        @Suppress("DEPRECATION")
        runCatching { host.startActivityForResult(Intent(Intent.ACTION_CREATE_DOCUMENT).apply {
            addCategory(Intent.CATEGORY_OPENABLE);setType(type);putExtra(Intent.EXTRA_TITLE,name)
        },51) }.onFailure {exporting=null;message("无法打开系统文件选择器")}
    }
    fun saved(result:Int,data:Intent?){
        val text=exporting ?: return
        exporting=null
        val uri=data?.data ?: return
        if(result!=Activity.RESULT_OK || uri.scheme!="content")return
        worker.execute {
            val ok=runCatching {requireNotNull(host.contentResolver.openOutputStream(uri,"wt")).bufferedWriter().use{it.write(text)}}.isSuccess
            host.runOnUiThread {message(if(ok)"文件已导出" else "保存失败，请检查空间和文件权限")}
        }
    }
}
