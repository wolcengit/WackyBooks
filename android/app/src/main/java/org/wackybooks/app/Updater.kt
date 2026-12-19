package org.wackybooks.app

import android.app.Activity
import android.app.AlertDialog
import android.content.Intent
import android.content.pm.PackageInfo
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.provider.Settings
import android.widget.ProgressBar
import android.widget.Toast
import androidx.core.content.FileProvider
import org.json.JSONObject
import java.io.File
import java.security.MessageDigest
import java.util.concurrent.Executor

@Suppress("DEPRECATION")
class Updater(private val host: Activity, private val io: Executor, private val active: (Site) -> Boolean) {
    private val pm = host.packageManager
    private val prefs = host.getSharedPreferences("updates",0)
    private val flags = if (Build.VERSION.SDK_INT>=28) PackageManager.GET_SIGNING_CERTIFICATES else PackageManager.GET_SIGNATURES
    private val installed = pm.getPackageInfo(host.packageName,flags)
    val version = installed.versionName.orEmpty()
    val code = installed.versionCode
    private var busy = false
    private var waiting: File? = null
    private fun message(text:String) = Toast.makeText(host,text,Toast.LENGTH_LONG).show()
    private fun signers(info:PackageInfo) = (if(Build.VERSION.SDK_INT>=28) info.signingInfo?.apkContentsSigners else info.signatures)?.toSet().orEmpty()
    fun check(site:Site, manual:Boolean) {
        if (busy) return
        val cookie=site.cookie() ?: return
        busy=true
        io.execute {
            val result=runCatching { site.json("/api/session",cookie=cookie) }
            host.runOnUiThread {
                busy=false
                if(!active(site)||site.cookie()!=cookie||host.isFinishing) return@runOnUiThread
                val session=result.getOrNull()
                val info=session?.optJSONObject("androidUpdate")
                if (info==null || info.optInt("code")<=code) {
                    if (manual) message(when {
                        session==null -> "检查失败，请检查网络"
                        !session.optBoolean("authenticated") -> "请重新登录"
                        info==null -> "本站未提供正式版更新信息"
                        else -> "当前已是本站最新版本 $version"
                    })
                    return@runOnUiThread
                }
                val key=site.origin+"/"+info.optInt("code")
                if (!manual && prefs.getLong(key,0)>System.currentTimeMillis()) return@runOnUiThread
                AlertDialog.Builder(host).setTitle("发现新版本 "+info.optString("version"))
                    .setMessage("当前版本 $version\n\n"+info.optString("notes").take(1600))
                    .setPositiveButton("下载并安装") { _,_-> download(site,cookie,info) }
                    .setNegativeButton("明天提醒") { _,_-> prefs.edit().putLong(key,System.currentTimeMillis()+86400000).apply() }
                    .setNeutralButton("忽略此版本") { _,_->prefs.edit().putLong(key,Long.MAX_VALUE).apply() }.show()
            }
        }
    }
    // Never forward a library session to a public release host.
    private fun releaseFile(name:String,start:Long=0):java.net.HttpURLConnection {
        var url=java.net.URL("https://github.com/wolcengit/WackyBooks/releases/latest/download/"+name)
        repeat(5){
            require(url.protocol=="https" && url.userInfo==null && url.port in listOf(-1,443) &&
                url.host in listOf("github.com","release-assets.githubusercontent.com","objects.githubusercontent.com"))
            val c=url.openConnection() as java.net.HttpURLConnection
            c.instanceFollowRedirects=false;c.connectTimeout=10000;c.readTimeout=20000
            c.setRequestProperty("Accept-Encoding","identity")
            if(start>0)c.setRequestProperty("Range","bytes=$start-")
            try {
                if(c.responseCode !in listOf(301,302,303,307,308))return c
                url=java.net.URL(url,requireNotNull(c.getHeaderField("Location")))
            }catch(e:Exception){c.disconnect();throw e}
            c.disconnect()
        }
        error("Too many redirects")
    }
    fun checkRelease(site:Site){
        if(busy)return
        val cookie=site.cookie() ?:return
        AlertDialog.Builder(host).setTitle("从 GitHub 检查更新？").setMessage("将连接 WackyBooks 的公开发布页。不会发送书库账号或登录凭据。")
            .setNegativeButton("取消",null).setPositiveButton("检查"){_,_->
                if(busy || !active(site))return@setPositiveButton
                busy=true
                io.execute {
                    val info=runCatching {
                        val c=releaseFile("WackyBooks.json")
                        try {
                            check(c.responseCode==200)
                            val buf=ByteArray(32769)
                            val n=c.inputStream.use {input->var n=0;while(n<buf.size){val r=input.read(buf,n,buf.size-n);if(r<0)break;n+=r};n}
                            require(n in 1..32768)
                            JSONObject(String(buf,0,n,Charsets.UTF_8)).apply {
                                require(getString("sha256").matches(Regex("[0-9a-f]{64}")) && getLong("size") in 1..268435456L && getInt("code")>0)
                            }
                        }finally{c.disconnect()}
                    }.getOrNull()
                    host.runOnUiThread {
                        busy=false
                        if(!active(site)||site.cookie()!=cookie||host.isFinishing)return@runOnUiThread
                        if(info==null)message("无法读取 GitHub 正式版信息，请检查网络或发布附件")
                        else if(info.getInt("code")<=code)message("GitHub 暂无更新版本")
                        else AlertDialog.Builder(host).setTitle("GitHub · "+info.optString("version").take(50))
                            .setMessage(info.optString("notes").take(1600)).setNegativeButton("取消",null)
                            .setPositiveButton("下载并安装"){_,_->download(site,cookie,info,true)}.show()
                    }
                }
            }.show()
    }
    private fun download(site:Site,cookie:String,info:JSONObject,github:Boolean=false) {
        if(busy) return
        val bar=ProgressBar(host,null,android.R.attr.progressBarStyleHorizontal)
        val dialog=AlertDialog.Builder(host).setTitle("正在下载安装包").setView(bar).setNegativeButton("取消",null).show()
        val cancel=java.util.concurrent.atomic.AtomicBoolean(false)
        dialog.setOnDismissListener { cancel.set(true) }
        busy=true
        io.execute {
            val result=runCatching {
                val dir=File(host.cacheDir,"updates").apply { mkdirs() }
                val file=File(dir,"WackyBooks.apk")
                val size=info.getLong("size")
                require(size in 1..268435456L)
                val digest=MessageDigest.getInstance("SHA-256")
                val checksum=info.getString("sha256")
                val stamp=File(dir,"download.version")
                if(!stamp.exists() || stamp.readText()!=checksum || file.length()>=size)file.delete()
                stamp.writeText(checksum)
                val start=file.length()
                val c=if(github)releaseFile("WackyBooks.apk",start) else site.connect("/api/android/apk",cookie).apply {
                    setRequestProperty("Accept-Encoding","identity")
                    if(start>0)setRequestProperty("Range","bytes=$start-")
                }
                try {
                    val resumed=c.responseCode==206 && start>0 && c.getHeaderField("Content-Range")=="bytes $start-${size-1}/$size"
                    check(c.responseCode==200 || resumed)
                    if(resumed)file.inputStream().use { input->
                        val buf=ByteArray(65536)
                        while(true){val n=input.read(buf);if(n<0)break;digest.update(buf,0,n)}
                    }
                    c.inputStream.use { input -> java.io.FileOutputStream(file,resumed).use { out ->
                        val buf=ByteArray(65536);var total=if(resumed)start else 0L
                        while(true) {
                            val n=input.read(buf); if(n<0) break
                            total+=n;check(total<=size && !cancel.get())
                            out.write(buf,0,n);digest.update(buf,0,n)
                            val progress=(total*100/size).toInt();bar.post{bar.progress=progress}
                        }
                        check(total==size)
                    } }
                } finally { c.disconnect() }
                check(digest.digest().joinToString(""){"%02x".format(it)}==info.getString("sha256"))
                val apk=requireNotNull(pm.getPackageArchiveInfo(file.path,flags))
                check(apk.packageName==host.packageName && apk.versionCode==info.getInt("code") && apk.versionCode>code)
                check(signers(installed).isNotEmpty() && signers(installed)==signers(apk))
                file
            }
            host.runOnUiThread {
                busy=false
                val aborted=cancel.get();dialog.dismiss()
                if (!aborted && active(site) && site.cookie()==cookie) result.fold(::install) { message("下载或签名校验失败，已停止安装") }
            }
        }
    }
    fun resume() {
        val file=waiting ?: return
        waiting=null
        if(pm.canRequestPackageInstalls()) install(file) else message("未允许安装，更新已取消")
    }
    private fun install(file:File) {
        runCatching {
            if (!pm.canRequestPackageInstalls()) {
                waiting=file
                host.startActivity(Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,Uri.parse("package:"+host.packageName)))
            } else {
                val uri=FileProvider.getUriForFile(host,host.packageName+".updates",file)
                host.startActivity(Intent(Intent.ACTION_VIEW).setDataAndType(uri,"application/vnd.android.package-archive").addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION))
            }
        }.onFailure { waiting=null;message("无法打开系统安装器，请从关于页面下载安装") }
    }
}
