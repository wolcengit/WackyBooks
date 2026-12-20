package org.wackybooks.app

import android.app.*
import android.app.job.*
import android.content.ComponentName
import java.util.concurrent.atomic.AtomicInteger
import android.content.Context
import android.content.Intent
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.os.SystemClock
import org.json.JSONArray
import org.json.JSONObject
import java.util.concurrent.Executors

/** Each resource has one writer. Persist requests without session cookies. */
class DownloadService : Service() {
    companion object {
        val lock=Any()
        private val running=mutableSetOf<String>()
        fun <T> exclusive(shelf:OfflineShelf,key:String,work:()->T):T {
            val name=shelf.scope+key
            synchronized(lock){check(running.add(name))}
            return try{work()}finally{synchronized(lock){running.remove(name)}}
        }
        fun cleanCopy(context:Context,shelf:OfflineShelf,key:String,saved:Long,protected:()->Boolean):Boolean=synchronized(lock){
            val entry=shelf.entry(key) ?:return false
            if(key.startsWith("local-") || entry.optLong("saved")!=saved || entry.optBoolean("outdated") ||
                running.contains(shelf.scope+key) || jobs(context).contains(shelf.scope+key) || protected())return false
            shelf.remove(key)
            shelf.entry(key)==null
        }
        private val ready=setOf("queued","wifi","waiting","storage","running")
        private fun jobs(c:Context)=c.getSharedPreferences("downloads",0)
        internal fun active(c:Context,site:Site,reader:String):Boolean {
            val p=c.getSharedPreferences("sites",0)
            return p.getString("origin",null)==site.origin && p.getString("reader",null)==reader
        }
        private fun records(c:Context,shelf:OfflineShelf)=jobs(c).all.filterKeys { it.startsWith(shelf.scope) && (it.substringAfterLast('/').startsWith("book-") || it.substringAfterLast('/').startsWith("track-")) }
            .map { (key,v)->key to JSONObject(v as String) }.sortedBy { it.second.optLong("created") }
        // A persisted system job can continue the queue after process death or reboot.
        fun schedule(c:Context,delay:Long=30000) {
            val scheduler=c.getSystemService(JobScheduler::class.java)
            val job=JobInfo.Builder(184,ComponentName(c,DownloadJob::class.java))
                .setPersisted(true).setRequiredNetworkType(JobInfo.NETWORK_TYPE_ANY)
                .setMinimumLatency(delay).setBackoffCriteria(30000,JobInfo.BACKOFF_POLICY_EXPONENTIAL).build()
            scheduler.schedule(job)
        }
        fun task(c:Context,shelf:OfflineShelf,name:String):JSONObject? =
            records(c,shelf).firstOrNull{it.second.optString("key")==name}?.second
        fun state(c:Context,shelf:OfflineShelf):JSONObject {
            val tasks=JSONArray()
            for((_,job) in records(c,shelf)) tasks.put(job)
            val volumes=shelf.destinations()
            val chosen=(0 until volumes.length()).firstNotNullOfOrNull { i->
                volumes.getJSONObject(i).takeIf {it.getString("id")==shelf.destination}
            }
            return JSONObject().put("type","downloads").put("destination",shelf.destination).put("volumes",volumes).put("tasks",tasks).put("used",shelf.bytes())
                .put("free",chosen?.opt("free")).put("directoryPicker",true).put("destinationAvailable",chosen!=null)
                .put("parallel",jobs(c).getInt("parallel",1)).put("rate",jobs(c).getInt("rate",0))
                .put("encrypted",shelf.encrypted).put("attachmentEncryption",true).put("stagingEncryption",true).put("prefetch",jobs(c).getBoolean(shelf.scope+"prefetch",false))
                .put("updateFiles",jobs(c).getBoolean(shelf.scope+"updateFiles",false))
                .put("wifi",jobs(c).getBoolean("wifi",false)).put("count",shelf.list().length())
        }
        fun stop(c:Context,shelf:OfflineShelf,clear:Boolean)=synchronized(lock) {
            val edit=jobs(c).edit()
            if(clear) edit.remove(shelf.scope+"prefetch").remove(shelf.scope+"updateFiles")
            for((k,j) in records(c,shelf)) {
                if(clear) edit.remove(k) else if(j.optString("state") in ready) edit.putString(k,j.put("state","paused").toString())
            }
            edit.apply()
        }
        fun control(c:Context,site:Site,reader:String,d:JSONObject,background:Boolean=false) {
            if(!active(c,site,reader)) return
            val shelf=OfflineShelf(c,site,reader)
            val action=d.optString("action")
            if(action=="state") return
            synchronized(lock) {
                val store=jobs(c);val edit=store.edit()
                when(action){
                    "encrypted" -> shelf.encrypted=d.optBoolean("value")
                    "destination" -> shelf.selectVolume(d.getString("value"))
                    "wifi" -> edit.putBoolean(action,d.optBoolean("value"))
                    "prefetch","updateFiles" -> edit.putBoolean(shelf.scope+action,d.optBoolean("value"))
                    "parallel" -> edit.putInt(action,d.optInt("value").coerceIn(1,3))
                    "rate" -> edit.putInt(action,d.optInt("value").coerceIn(0,8192))
                }
                if(action=="enqueue") {
                    val items=d.getJSONArray("items")
                    for(i in 0 until items.length()) {
                        val j=items.getJSONObject(i);val key=j.optString("kind")+"-"+j.optLong("id")
                        if(!key.matches(Regex("(book|track)-[1-9][0-9]*"))) continue
                        val name=shelf.scope+key
                        if(store.contains(name) || j.optBoolean("automatic") && shelf.entry(key)!=null) continue
                        j.put("created",System.currentTimeMillis()+i).put("state","queued").put("key",key).put("done",0).put("size",-1).put("speed",0)
                        edit.putString(name,j.toString())
                    }
                } else for ((name,j) in records(c,shelf)) {
                    val key=j.getString("key")
                    if(!key.matches(Regex("(book|track)-[0-9]+"))) continue
                    if(action=="recover") {
                        if(j.optString("state")=="running" && name !in running) edit.putString(name,j.put("state","queued").toString())
                    } else if(key==d.optString("key") || d.optString("key")=="*") when(action){
                        "pause" -> edit.putString(name,j.put("state","paused").toString())
                        "first" -> if(name !in running)edit.putString(name,j.put("created",0).toString())
                        "retry" -> if(j.optString("state")!="running") edit.putString(name,j.put("attempt",0).put("after",0).put("state","queued").toString())
                        "cancel" -> { edit.remove(name);shelf.discardPartial(key) }
                    }
                }
                if(background)check(edit.commit()) else edit.apply()
                if(records(c,shelf).none{it.second.optString("state") in ready}) return
            }
            schedule(c)
            if(!background)c.startForegroundService(Intent(c,DownloadService::class.java))
        }
        fun remaining(c:Context):Boolean {
            val p=c.getSharedPreferences("sites",0)
            val site=Site(p.getString("origin",null) ?: return false)
            val reader=p.getString("reader",null) ?: return false
            return records(c,OfflineShelf(c,site,reader)).any{ it.second.optString("state") in ready }
        }
        private fun allowed(c:Context):Boolean {
            val net=c.getSystemService(ConnectivityManager::class.java)
            return !jobs(c).getBoolean("wifi",false) || net.getNetworkCapabilities(net.activeNetwork)?.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)==true
        }
        fun drain(c:Context,notify:(String,Int)->Unit={_,_->}) {
            val prefs=c.getSharedPreferences("sites",0)
            val site=Site(prefs.getString("origin",null) ?: return)
            val reader=prefs.getString("reader",null) ?: return
            val shelf=OfflineShelf(c,site,reader)
            val store=jobs(c)
            while(active(c,site,reader) && !Thread.currentThread().isInterrupted) {
                val (key,j)=synchronized(lock) {
                    val tasks=records(c,shelf).filter { (key,j)->key !in running && j.optString("state") in ready }
                    if(tasks.isEmpty() || running.size>=store.getInt("parallel",1))return
                    if(!allowed(c)) {
                        for((key,j) in tasks) store.edit().putString(key,j.put("state","wifi").toString()).apply()
                        return
                    }
                    val next=tasks.firstOrNull { (key,j)->
                        if(!shelf.canDownload(j.getString("key"))){
                            if (j.optString("state")!="storage")store.edit().putString(key,j.put("state","storage")
                                .put("error","请重新连接存储卷或重新授权原目录。").toString()).apply()
                            false
                        } else j.optString("state")=="storage" || j.optLong("after")<=System.currentTimeMillis()
                    } ?: return
                    running.add(next.first)
                    store.edit().putString(next.first,next.second.put("state","running").toString()).apply();next
                }
                val started=SystemClock.elapsedRealtime();var baseline=-1L
                var last=0L;var bytes=0L
                fun current()=store.getString(key,null)?.let {JSONObject(it).optString("state")=="running"}==true && active(c,site,reader)
                try {
                    shelf.download(j) {done,size ->
                        if(baseline<0)baseline=done
                        val cap=store.getInt("rate",0)
                        if(cap>0 && done!=size){
                            val delay=(done-baseline)*1000/(cap*1024L)-(SystemClock.elapsedRealtime()-started)
                            if(delay>0)Thread.sleep(delay.coerceAtMost(2000))
                        }
                        val now=SystemClock.elapsedRealtime()
                        if(now-last>=500 || done==size) synchronized(lock) {
                            check(current() && allowed(c) && !Thread.currentThread().isInterrupted)
                            val rate=if(last==0L) 0 else (done-bytes)*1000/(now-last).coerceAtLeast(1)
                            last=now;bytes=done
                            store.edit().putString(key,j.put("done",done).put("size",size).put("speed",rate).toString()).apply()
                            notify(j.optString("title"),if(size>0) (done*100/size).toInt() else -1)
                        }
                    }
                    synchronized(lock) { if(current()) store.edit().remove(key).apply() }
                } catch(e:Exception) {
                    synchronized(lock) {
                        if(current()) {
                            val attempts=j.optInt("attempt")
                            val state=when {
                                e is OfflineShelf.StorageUnavailable || !shelf.canDownload(j.getString("key")) -> "storage"
                                !allowed(c) -> "wifi"
                                e is InterruptedException || Thread.currentThread().isInterrupted -> "queued"
                                attempts<5 && (e is java.io.IOException || e is ResponseError && (e.status>=500 || e.status==429)) -> {
                                    j.put("attempt",attempts+1).put("after",System.currentTimeMillis()+(30000L shl attempts));"waiting"
                                }
                                else -> "failed"
                            }
                            val error=if(state=="storage")"请重新连接存储卷或重新授权原目录。" else when(e){is ResponseError->"服务器返回 "+e.status;is java.io.IOException->"网络或文件读写失败";else->"请检查剩余空间、文件版本和转码支持"}
                            store.edit().putString(key,j.put("state",state).put("error",error).toString()).apply()
                            if(e is InterruptedException)Thread.currentThread().interrupt()
                        }
                        if(!store.contains(key)) shelf.discardPartial(j.getString("key"))
                    }
                } finally { synchronized(lock){running.remove(key)} }
            }
        }
    }
    private val outstanding=AtomicInteger()
    @Volatile private var latest=0
    private val worker=Executors.newFixedThreadPool(3)
    private val manager by lazy {getSystemService(NotificationManager::class.java)}
    private fun notification(text:String,pct:Int=-1):Notification {
        val open=PendingIntent.getActivity(this,7,Intent(this,MainActivity::class.java).setFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP),PendingIntent.FLAG_IMMUTABLE)
        return Notification.Builder(this,"downloads").setSmallIcon(R.drawable.book).setContentTitle("WackyBooks · 离线下载")
            .setContentText(text).setOnlyAlertOnce(true).setOngoing(true).setContentIntent(open).setProgress(100,pct.coerceAtLeast(0),pct<0).build()
    }
    override fun onBind(intent:Intent?)=null
    override fun onStartCommand(intent:Intent?,flags:Int,startId:Int):Int {
        manager.createNotificationChannel(NotificationChannel("downloads","离线下载",NotificationManager.IMPORTANCE_LOW))
        startForeground(183,notification("正在准备下载"))
        val count=jobs(this).getInt("parallel",1)
        outstanding.addAndGet(count);latest=startId

        repeat(count) { worker.execute {
            try { drain(this){title,pct->manager.notify(183,notification(title,pct))} }
            finally {if(outstanding.decrementAndGet()==0)stopSelfResult(latest)}
        } }
        return START_NOT_STICKY
    }
    override fun onTimeout(startId:Int,fgsType:Int) { worker.shutdownNow();stopSelf() }
    override fun onDestroy() { worker.shutdownNow();super.onDestroy() }
}

class DownloadJob:JobService(){
    private var task:Thread?=null
    override fun onStartJob(params:JobParameters):Boolean {
        val prefs=getSharedPreferences("sites",0)
        val origin=prefs.getString("origin",null) ?:return false
        SiteProfiles.prepare(this,Site(origin))
        val t=Thread {
            try { DownloadService.drain(this) } finally {
                val owner=Thread.currentThread()
                mainHandler.post { if(task===owner) {task=null;jobFinished(params,DownloadService.remaining(this))} }
            }
        }
        task=t;t.start();return true
    }
    private val mainHandler=android.os.Handler(android.os.Looper.getMainLooper())
    override fun onStopJob(params:JobParameters):Boolean {task?.interrupt();task=null;return true}
}
