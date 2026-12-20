package org.wackybooks.app

import android.app.job.JobInfo
import android.app.job.JobParameters
import android.app.job.JobScheduler
import android.app.job.JobService
import android.content.ComponentName
import android.content.Context
import android.net.Uri
import android.os.Handler
import android.os.Looper
import org.json.JSONArray
import org.json.JSONObject
import java.util.concurrent.TimeUnit

/** The periodic job uses the active site's WebView session and the regular download queue. */
internal object AlbumSubscriptions {
    const val jobId=185
    private val lock=Any()
    private val running=mutableSetOf<String>()
    private val playable=setOf("mp3","mp4","m4a","aac","wav","flac","ogg","opus")
    private fun preferences(c:Context)=c.getSharedPreferences("album-subscriptions",0)
    private fun key(entry:JSONObject)=entry.optString("library") to entry.optString("name")
    private fun entries(raw:String?)=JSONArray(raw ?: "[]")
    private fun JSONArray.objects()=(0 until length()).mapNotNull(::optJSONObject)

    fun configured(c:Context,shelf:OfflineShelf,input:JSONArray) {
        synchronized(lock) {
            if(!DownloadService.active(c,shelf.site,shelf.reader))return
            val prefs=preferences(c)
            val raw=prefs.getString(shelf.scope,null)
            val previous=entries(raw).objects().associateBy(::key)
            val next=JSONArray()
            for(entry in input.objects().distinctBy(::key).take(64)){
                val (library,name)=key(entry)
                if(library.toLongOrNull()?.let {it>0}!=true || name.isBlank() || name.length>512)continue
                val old=previous[library to name]
                if(old!=null)next.put(old) else {
                    // The first check establishes a baseline and downloads no existing tracks.
                    // Keep the baseline of a subscription migrated from the web settings.
                    val saved=entry.optJSONArray("seen")
                    val seen=if(entry.optBoolean("initialized") && saved!=null && saved.length()<=10000)
                        JSONArray().apply {for(i in 0 until saved.length())saved.optLong(i).takeIf {it>0}?.let {put(it)}} else null
                    next.put(JSONObject().put("name",name).put("library",library).put("seen",seen))
                }
            }
            val current=next.toString()
            if(current!=raw)check(prefs.edit().putString(shelf.scope,current).commit())
            val scheduler=c.getSystemService(JobScheduler::class.java)
            if(next.length()==0)scheduler.cancel(jobId)
            else if(scheduler.getPendingJob(jobId)==null) {
                val job=JobInfo.Builder(jobId,ComponentName(c,AlbumSubscriptionJob::class.java))
                    .setPersisted(true).setRequiredNetworkType(JobInfo.NETWORK_TYPE_ANY)
                    .setPeriodic(TimeUnit.MINUTES.toMillis(30)).build()
                check(scheduler.schedule(job)==JobScheduler.RESULT_SUCCESS)
            }
        }
    }

    fun forget(c:Context,shelf:OfflineShelf) {
        synchronized(lock) {
            preferences(c).edit().remove(shelf.scope).commit()
            c.getSystemService(JobScheduler::class.java).cancel(jobId)
        }
    }

    fun checkAlbums(c:Context,shelf:OfflineShelf):Boolean {
        val store=preferences(c)
        val raw=synchronized(lock) {
            val saved=store.getString(shelf.scope,null) ?:return false
            if(saved=="[]" || !running.add(shelf.scope))return false
            saved
        }
        try {
            fun active()=!Thread.currentThread().isInterrupted && DownloadService.active(c,shelf.site,shelf.reader)
            if(!active())return false
            val cookie=shelf.site.cookie() ?:return false
            val session=shelf.site.json("/api/session",cookie=cookie)
            if(!session.optBoolean("authenticated") || session.optString("readerKey")!=shelf.reader)return false
            val albums=entries(raw)
            var successes=0
            val downloads=JSONArray()
            for(album in albums.objects()){
                val (library,name)=key(album)
                val before=album.optJSONArray("seen")
                val seen=if(before==null)emptySet() else (0 until before.length()).map {before.getLong(it)}.toSet()
                val latest=linkedMapOf<Long,JSONObject>()
                val complete=runCatching {
                    var offset=0
                    while(active()){
                        val q=Uri.Builder().appendQueryParameter("kind","music").appendQueryParameter("view","tracks")
                            .appendQueryParameter("album",name).appendQueryParameter("library",library)
                            .appendQueryParameter("limit","100").appendQueryParameter("offset",offset.toString()).build().encodedQuery
                        val batch=shelf.site.json("/api/audio?$q",cookie=cookie)
                        val total=batch.getInt("total")
                        check(total in 0..10000)
                        val tracks=batch.getJSONArray("items")
                        for(item in tracks.objects())item.optLong("ID").takeIf {it>0}?.let {latest[it]=item}
                        offset+=tracks.length()
                        if(tracks.length()==0 || offset>=total)break
                        check(offset<10000)
                    }
                    check(active())
                }.isSuccess
                if(!complete)continue
                val accepted=mutableListOf<Long>()
                for((id,item) in latest){
                    val format=item.optString("Format")
                    if(before!=null && id !in seen && format.matches(Regex("[a-z0-9]{1,12}"))) {
                        if(downloads.length()>=200)continue
                        downloads.put(JSONObject().put("id",id).put("kind","track").put("format",format).put("automatic",true)
                            .put("convert",format !in playable).put("cue",item.optBoolean("Cue"))
                            .put("title",item.optString("DisplayName").ifBlank {item.optString("Title")})
                            .put("artist",item.optString("Artist")).put("album",name))
                    }
                    accepted.add(id)
                }
                album.put("seen",JSONArray(accepted))
                successes++
            }
            return synchronized(lock) {
                if(successes==0 || !active() || shelf.site.cookie()!=cookie || store.getString(shelf.scope,null)!=raw)return false
                if(downloads.length()>0)DownloadService.control(c,shelf.site,shelf.reader,
                    JSONObject().put("action","enqueue").put("items",downloads),background=true)
                check(store.edit().putString(shelf.scope,albums.toString()).commit())
                true
            }
        } finally {synchronized(lock){running.remove(shelf.scope)}}
    }
}

class AlbumSubscriptionJob:JobService(){
    private val main=Handler(Looper.getMainLooper())
    private var task:Thread?=null

    override fun onStartJob(params:JobParameters):Boolean {
        val prefs=getSharedPreferences("sites",0)
        val origin=prefs.getString("origin",null) ?:return false
        val reader=prefs.getString("reader",null) ?:return false
        val shelf=runCatching {
            val site=Site(origin)
            SiteProfiles.prepare(this,site)
            OfflineShelf(this,site,reader)
        }.getOrNull() ?:return false
        val worker=Thread {
            try {runCatching {AlbumSubscriptions.checkAlbums(this,shelf)}}
            finally {
                val finished=Thread.currentThread()
                main.post {if(task===finished){task=null;jobFinished(params,false)}}
            }
        }
        task=worker
        worker.start()
        return true
    }
    override fun onStopJob(params:JobParameters):Boolean {
        task?.interrupt()
        task=null
        return false
    }
}
