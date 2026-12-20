package org.wackybooks.app

import android.annotation.SuppressLint
import android.app.Activity
import android.app.AlertDialog
import android.content.Intent
import android.graphics.Color
import android.graphics.drawable.GradientDrawable
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.text.InputType
import android.view.*
import android.webkit.*
import android.widget.*
import androidx.browser.customtabs.CustomTabsIntent
import androidx.core.view.ViewCompat
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.webkit.JavaScriptReplyProxy
import androidx.webkit.WebViewCompat
import org.json.JSONObject
import java.io.ByteArrayInputStream
import java.util.concurrent.Executors

@androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)
class MainActivity : Activity() {
    private val prefs by lazy { getSharedPreferences("sites", MODE_PRIVATE) }
    private val pendingAudio by lazy { PendingAudio(this) }
    private val worker = Executors.newCachedThreadPool()
    private lateinit var root: FrameLayout
    @Volatile private var web: WebView? = null
    internal var detectWebRuntime:()->WebRuntime={WebRuntime.detect()}
    private lateinit var runtime:WebRuntime
    private var site: Site? = null
    private var bridge: JavaScriptReplyProxy? = null
    private var custom: View? = null
    private var video:VideoPanel?=null
    private fun startVideo(target:Site,data:JSONObject,shelf:OfflineShelf?=null) {
        if(video!=null || data.optLong("id")<=0 || !prefs.contains("reader")) return
        val panel=VideoPanel(this,target,data,shelf,{event->
            if(runtime.offlineAvailable) bridge?.postMessage(event.toString())
        },::closeVideo)
        video=panel;root.addView(panel,-1,-1)
        runCatching {panel.play()}.onFailure {
            closeVideo()
            if(shelf!=null)bridge?.postMessage(JSONObject().put("type","videoState").put("id",data.optLong("id"))
                .put("closed",true).put("offlineFailure",true).toString())
            else toast("无法加载视频")
        }
    }
    private fun closeVideo() {
        val panel=video ?: return
        video=null;panel.close();root.removeView(panel)
    }
    override fun onPictureInPictureModeChanged(active:Boolean,config:android.content.res.Configuration) {
        super.onPictureInPictureModeChanged(active,config);video?.pip(active)
    }
    private var fullCallback: WebChromeClient.CustomViewCallback? = null
    private var fileCallback:ValueCallback<Array<Uri>>?=null
    private var download: Triple<Site, Uri, String?>? = null
    private data class ArchiveRequest(val shelf:OfflineShelf,val password:CharArray?)
    private var archive:ArchiveRequest?=null
    private var directoryTarget:Pair<Site,String>?=null
    private var request = 0
    private var oidcPending:MobileLoginState.Pending?=null
    private var oidcRedeeming:String?=null
    private var oidcDialog:AlertDialog?=null
    private var offline = false
    private val shelfWorker = Executors.newSingleThreadExecutor()
    private val albumWorker = Executors.newSingleThreadExecutor()
    private var mobileOIDC = false
    private val green get() = getColor(R.color.leaf)
    private val paper get() = getColor(R.color.paper)
    private val updater by lazy { Updater(this,worker) { it===site && !isDestroyed && web!=null && !offline } }
    private var checked = ""
    private val actions by lazy {ReaderActions(this,worker){token,ok->post("speechDone",JSONObject().put("token",token).put("ok",ok))}}
    private var reading = false
    private var authenticating = false
    private var locked = false
    private var incoming: Uri? = null
    private val network = object : android.net.ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network:android.net.Network) = runOnUiThread {
            if (!isDestroyed && hasWindowFocus()) {
                recover()
                post("connected")
            }
        }
    }
    private fun recover() {
        if(!runtime.offlineAvailable)return
        val target=site ?: return
        val key=prefs.getString("reader",null) ?: return
        SiteProfiles.prepare(this,target)
        runCatching { DownloadService.control(this,target,key,JSONObject().put("action","recover")) }
    }
    private fun stopDownloads(clear:Boolean=false) {
        val origin=prefs.getString("origin",null) ?: return
        val key=prefs.getString("reader",null) ?: return
        DownloadService.stop(this,OfflineShelf(this,Site(origin),key),clear)
    }
    private fun readerBrightness(value:Double)=if(!value.isFinite() || value<=0) -1f else value.toFloat().coerceIn(.03f,1f)
    private fun readerMode(enabled:Boolean) {
        reading=enabled
        if(enabled && prefs.getBoolean("awake",false)) window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        else window.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        window.attributes=window.attributes.apply {screenBrightness=if(enabled) prefs.getFloat("brightness",-1f) else -1f}
    }
    override fun dispatchKeyEvent(event:KeyEvent):Boolean {
        if(reading && prefs.getBoolean("volume",false) && event.keyCode in listOf(KeyEvent.KEYCODE_VOLUME_UP,KeyEvent.KEYCODE_VOLUME_DOWN)) {
            if(event.action==KeyEvent.ACTION_DOWN) post(if(event.keyCode==KeyEvent.KEYCODE_VOLUME_UP) "previous" else "next")
            return true
        }
        return super.dispatchKeyEvent(event)
    }
    private fun client() {
        val data=JSONObject().put("type","client").put("version",updater.version).put("code",updater.code).put("capabilities",3).put("periodicAlbums",true).put("offlineComic",true).put("offlineOffice",true).put("audioSnapshot",true).put("audioQueueSnapshot",true).put("audioPendingList",true).put("narration",true).put("backgroundNarration",true).put("fontPicker",true).put("annotationExport",true).put("encryptedBackups",true)
            .put("webview",WebView.getCurrentWebViewPackage()?.versionName).put("android",Build.VERSION.RELEASE)
            .put("brightness",prefs.getFloat("brightness",-1f).toDouble()).put("secure",getSystemService(android.app.KeyguardManager::class.java).isDeviceSecure)
        for(name in listOf("awake","volume","lock")) data.put(name,prefs.getBoolean(name,false))
        if(runtime.offlineAvailable)bridge?.postMessage(data.toString())
    }
    private var deferredBookLink:HTTPSBookLink?=null
    private fun unlocked(){
        locked=false;root.visibility=View.VISIBLE
        val link=deferredBookLink
        deferredBookLink=null
        if(link!=null)openBookLink(link) else handleLogin()
    }
    private fun unlock() {
        if(authenticating || !locked) return
        val manager=getSystemService(android.app.KeyguardManager::class.java)
        if(!manager.isDeviceSecure) {unlocked();return}
        authenticating=true
        fun finishCheck(ok:Boolean) {
            authenticating=false
            if(!ok) {finish();return}
            unlocked()
        }
        if(Build.VERSION.SDK_INT>=30) {
            val prompt=android.hardware.biometrics.BiometricPrompt.Builder(this).setTitle("解锁 WackyBooks")
                .setAllowedAuthenticators(android.hardware.biometrics.BiometricManager.Authenticators.BIOMETRIC_STRONG or android.hardware.biometrics.BiometricManager.Authenticators.DEVICE_CREDENTIAL).build()
            prompt.authenticate(android.os.CancellationSignal(),mainExecutor,object:android.hardware.biometrics.BiometricPrompt.AuthenticationCallback(){
                override fun onAuthenticationSucceeded(result:android.hardware.biometrics.BiometricPrompt.AuthenticationResult) = finishCheck(true)
                override fun onAuthenticationError(code:Int,message:CharSequence) = finishCheck(false)
            })
        } else {
            @Suppress("DEPRECATION") val intent=manager.createConfirmDeviceCredentialIntent("解锁 WackyBooks",null)
            if(intent==null) finishCheck(false) else startActivityForResult(intent,44)
        }
    }
    override fun onStop() {
        if(prefs.getBoolean("lock",false) && !authenticating && !isInPictureInPictureMode) {locked=true;root.visibility=View.INVISIBLE}
        super.onStop()
    }
    override fun onNewIntent(intent:Intent) {
        super.onNewIntent(intent)
        if(intent.data?.scheme=="wackybooks" && intent.data?.host=="oidc") incoming=intent.data
        else shortcut(intent)
    }
    private val linkHost by lazy {
        @Suppress("DEPRECATION")
        packageManager.getApplicationInfo(packageName,android.content.pm.PackageManager.GET_META_DATA)
            .metaData?.getString("org.wackybooks.APP_LINK_HOST")
    }
    private fun openBookLink(link:HTTPSBookLink){
        if(locked){deferredBookLink=link;return}
        val configured=prefs.getString("origin",null)
        fun open(){probe(link.site,true,requestedRoute=link.route)}
        fun cancel(){if(web==null){if(configured==null)settings() else probe(Site(configured),true)}}
        if(link.site.origin==configured)open()
        else AlertDialog.Builder(this).setTitle("打开书库链接").setMessage("连接 "+link.site.origin+" 并打开书籍？")
            .setPositiveButton("连接"){_,_->open()}.setNegativeButton("取消"){_,_->cancel()}
            .setOnCancelListener{cancel()}.show()
    }
    private fun shortcut(intent:Intent):Boolean {
        val configured=prefs.getString("origin",null)
        val appLink=if(intent.action==Intent.ACTION_VIEW)HTTPSBookLink.parse(intent.data,configured,linkHost) else null
        if(appLink!=null){openBookLink(appLink);return true}
        val origin=configured ?: return false
        if(intent.action=="org.wackybooks.RESUME") {
            val route=prefs.getString("last-read",null) ?: return false
            prefs.edit().putString("route",route).apply();disposeWeb();probe(Site(origin),true);return true
        }
        if(intent.action in listOf(Intent.ACTION_VIEW,Intent.ACTION_SEND) && intent.type!=null) {
            val reader=prefs.getString("reader",null) ?: return false
            @Suppress("DEPRECATION") val uri=intent.data ?: intent.getParcelableExtra<Uri>(Intent.EXTRA_STREAM) ?: return false
            if(uri.scheme!="content" || uri.authority==packageName+".updates") return false
            val target=Site(origin)
            AlertDialog.Builder(this).setTitle("保存到本机离线书架？").setMessage("本地文档和阅读位置仅保存在此设备，退出账号时可选择保留。")
                .setPositiveButton("保存") {_,_->importLocal(target,reader,uri,intent.type)}
                .setNegativeButton("取消"){_,_->if(web==null)settings()}.setOnCancelListener {if(web==null)settings()}.show()
            return true
        }
        if(intent.action=="org.wackybooks.OFFLINE" && prefs.contains("reader")) { offlineShelf(Site(origin));return true }
        val uri=intent.data ?: return false
        if(uri.scheme=="wackybooks" && uri.host=="read" && uri.lastPathSegment?.matches(Regex("[1-9][0-9]*"))==true && uri.getQueryParameter("site")==origin) {
            prefs.edit().putString("route","read/"+uri.lastPathSegment).apply()
            disposeWeb();probe(Site(origin),true);return true
        }
        return false
    }
    private fun dp(n: Int) = (n * resources.displayMetrics.density).toInt()
    private fun toast(text: String) = Toast.makeText(this, text, Toast.LENGTH_LONG).show()

    override fun onCreate(state: Bundle?) {
        super.onCreate(state)
        runtime=detectWebRuntime()
        WindowCompat.setDecorFitsSystemWindows(window, false)
        val light=resources.configuration.uiMode and android.content.res.Configuration.UI_MODE_NIGHT_MASK != android.content.res.Configuration.UI_MODE_NIGHT_YES
        WindowCompat.getInsetsController(window,window.decorView).apply {isAppearanceLightNavigationBars=light;isAppearanceLightStatusBars=light}
        root = FrameLayout(this)
        root.setBackgroundColor(paper)
        setContentView(root)
        ViewCompat.setOnApplyWindowInsetsListener(root) { v, insets ->
            val pad = insets.getInsets(WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout() or WindowInsetsCompat.Type.ime())
            v.setPadding(pad.left,pad.top,pad.right,pad.bottom)
            WindowInsetsCompat.CONSUMED
        }
        if (Build.VERSION.SDK_INT >= 33) onBackInvokedDispatcher.registerOnBackInvokedCallback(0) { back() }
        locked=prefs.getBoolean("lock",false)
        if(locked) root.visibility=View.INVISIBLE
        getSystemService(android.net.ConnectivityManager::class.java).registerDefaultNetworkCallback(network)
        val offlineIntent=Intent(this,MainActivity::class.java).setAction("org.wackybooks.OFFLINE")
        worker.execute { runCatching { getSystemService(android.content.pm.ShortcutManager::class.java).dynamicShortcuts=listOf(android.content.pm.ShortcutInfo.Builder(this,"offline").setShortLabel("离线书架").setIcon(android.graphics.drawable.Icon.createWithResource(this,R.drawable.book)).setIntent(offlineIntent).build()) } }
        if(intent.data?.scheme=="wackybooks" && intent.data?.host=="oidc")incoming=intent.data
        if(shortcut(intent)) return
        val saved = prefs.getString("origin", null)
        if (saved != null && !runtime.available) { webViewUnavailable(Site(saved));return }
        if (saved == null) settings() else probe(Site(saved), true)
    }

    private fun sitePage(target:Site,route:String)=Uri.parse(target.origin+"/#"+route)

    private fun openBrowser(uri:Uri) {
        runCatching { startActivity(WebRuntime.browserIntent(uri)) }
            .onFailure { toast("无法打开浏览器，请安装浏览器或在浏览器中输入站点地址") }
    }
    private fun updateWebView() {
        val provider=runCatching {WebView.getCurrentWebViewPackage()?.packageName}.getOrNull() ?: "com.google.android.webview"
        runCatching { startActivity(Intent(Intent.ACTION_VIEW,Uri.parse("market://details?id="+provider))) }
            .onFailure { toast("请在系统设置中启用 WebView，或通过设备的应用商店更新") }
    }
    private fun webViewUnavailable(target:Site) {
        val route=prefs.getString("route","home").orEmpty()
        settings("系统 WebView 无法启动。请启用或更新 WebView，离线内容会保留。",sitePage(target,route))
    }
    private fun settings(message: String = "", fallback:Uri?=null) {
        request++
        exitFull()
        disposeWeb()
        root.removeAllViews()
        val scroll = ScrollView(this).apply { isFillViewport = true }
        root.addView(scroll)
        val column = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL or Gravity.CENTER_VERTICAL
            setPadding(dp(30),dp(28),dp(30),dp(28))
        }
        scroll.addView(column)
        fun line(text: String, size: Float, color: Int = green) = TextView(this).apply {
            this.text = text
            textSize = size
            setTextColor(color)
            gravity = Gravity.CENTER
            setPadding(0,dp(6),0,dp(6))
            column.addView(this)
        }
        column.addView(ImageView(this).apply { setImageResource(R.drawable.book) },dp(72),dp(72))
        line("WackyBooks",30f).setTypeface(android.graphics.Typeface.SERIF,android.graphics.Typeface.BOLD)
        line("连接你的书库",20f).setPadding(0,dp(30),0,dp(12))
        val address = EditText(this).apply {
            hint = "https://books.example.org"
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI
            isSingleLine = true
            textSize = 16f
            setText(prefs.getString("origin",""))
            setPadding(dp(12),dp(12),dp(12),dp(12))
            background = GradientDrawable().apply { setColor(paper); cornerRadius=dp(10).toFloat(); setStroke(dp(1),green) }
        }
        column.addView(address,-1,dp(52))
        line("请输入服务器根地址。局域网 HTTP 仅支持私有 IPv4 地址。",13f,getColor(R.color.ink))
        val status = line(message,14f,Color.rgb(165,70,44))
        fun button(label: String, primary: Boolean, action: () -> Unit) {
            column.addView(Button(this).apply {
                text = label
                setTextColor(if (primary) paper else green)
                background = GradientDrawable().apply { setColor(if (primary) green else Color.TRANSPARENT); cornerRadius=dp(10).toFloat() }
                setOnClickListener { action() }
            }, -1, dp(50))
        }
        fun connect(open: Boolean) {
            val target = runCatching { Site(address.text.toString()) }.getOrNull()
            if (target == null) { status.text="请输入有效的 HTTPS 地址或局域网 IP 地址"; return }
            fun start() { status.text="正在连接…"; probe(target,open,status) }
            if (target.cleartext) AlertDialog.Builder(this).setTitle("使用明文连接？")
                .setMessage("连接 ${target.origin} 时，密码和媒体内容可能被网络中的其他人读取。仅在信任的局域网中继续。")
                .setNegativeButton("取消",null).setPositiveButton("继续") { _,_ -> start() }.show()
            else start()
        }
        if(fallback!=null)button("在浏览器打开",true){openBrowser(fallback)}
        if(!runtime.offlineAvailable)button("更新系统 WebView",false){updateWebView()}
        button("连接服务器",fallback==null) { connect(true) }
        button("测试连接",false) { connect(false) }
        val saved=prefs.getString("origin",null)
        if(saved!=null && prefs.contains("reader") && runtime.offlineAvailable)button("离线书架",false){offlineShelf(Site(saved))}
        if(saved!=null && fallback==null && !runtime.offlineAvailable)button("在浏览器打开",false){
            openBrowser(sitePage(Site(saved),prefs.getString("route","home").orEmpty()))
        }
        prefs.getStringSet("recent",emptySet())?.sorted()?.forEach { origin ->
            button(origin,false) { address.setText(origin) }
            column.getChildAt(column.childCount-1).setOnLongClickListener {
                AlertDialog.Builder(this).setTitle("从最近服务器移除？").setMessage(origin).setNegativeButton("取消",null)
                    .setPositiveButton("移除") { _,_-> prefs.edit().putStringSet("recent",prefs.getStringSet("recent",emptySet()).orEmpty()-origin).apply();settings() }.show()
                true
            }
        }
    }

    private fun probe(target: Site, open: Boolean, status: TextView? = null, requestedRoute:String?=null) {
        runtime=detectWebRuntime()
        if(open && !runtime.available){
            settings("系统 WebView 无法启动。请启用或更新 WebView，离线内容会保留。",
                sitePage(target,requestedRoute ?: if(prefs.getString("origin",null)==target.origin)prefs.getString("route","home").orEmpty() else "home"))
            return
        }
        val generation = ++request
        worker.execute {
            val result = runCatching {
                target.json("/api/session").also { require(it.has("authenticated") && it.has("setup")) }
            }
            runOnUiThread {
                if (generation != request || isDestroyed) return@runOnUiThread
                if (result.isFailure) {
                    val msg = "无法连接书库，请检查地址、网络和证书。\n" + result.exceptionOrNull()?.javaClass?.simpleName
                    if (status != null) status.text=msg else settings(msg)
                } else if (!open) status?.text="连接成功"
                else {
                    val old=prefs.getString("origin",null)
                    val changingSite=old!=null && old!=target.origin
                    SiteProfiles.prepare(this,target)
                    val recent=(listOf(target.origin)+prefs.getStringSet("recent",emptySet()).orEmpty()).distinct().take(5)
                    fun commitTarget():Boolean {
                        if(generation!=request||isDestroyed)return false
                        val edit=prefs.edit().putString("origin",target.origin).putStringSet("recent",recent.toSet())
                        if(changingSite)edit.remove("route").remove("last-read").remove("reader").remove("widget")
                        if(requestedRoute!=null)edit.putString("route",requestedRoute)
                        return edit.commit()
                    }
                    fun opened(){
                        if(generation!=request || isDestroyed)return
                        mobileOIDC=result.getOrThrow().optBoolean("mobileOIDC")
                        if(changingSite)LibraryWidget.refresh(this)
                        if(requestedRoute!=null)disposeWeb()
                        openSite(target)
                    }
                    if(changingSite){
                        clearMobileLogin(requireNotNull(old))
                        stopDownloads();stopService(Intent(this,PlaybackService::class.java));stopService(Intent(this,NarrationService::class.java))
                        closeVideo();disposeWeb()
                    }
                    if(changingSite && !runtime.isolatedProfiles) {
                        SiteProfiles.switchLegacy(this,Site(requireNotNull(old)),target,::commitTarget){ok->
                            if(ok)opened()
                            else if(generation==request && !isDestroyed)settings("无法安全切换站点，请稍后重试")
                        }
                    } else if(commitTarget())opened()
                    else settings("无法保存站点配置")
                }
            }
        }
    }

    @Suppress("DEPRECATION")
    private fun chooseFile(view:WebView,callback:ValueCallback<Array<Uri>>,types:Array<String>):Boolean {
        if(view!==web)return false
        val accepted=types.flatMap {it.split(',')}.map {it.trim()}
        val font=accepted.any {it.startsWith("font/") || it in listOf(".ttf",".otf",".woff",".woff2")}
        if(!font && (offline || accepted.none{it=="application/json"||it==".json"}))return false
        fileCallback?.onReceiveValue(null);fileCallback=callback
        val intent=Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType(if(font)"*/*" else "application/json")
        runCatching {startActivityForResult(intent,52)}.onFailure {fileCallback=null;callback.onReceiveValue(null)}
        return true
    }
    @SuppressLint("SetJavaScriptEnabled")
    private fun openSite(target: Site) {
        if (isDestroyed) return
        exitFull()
        disposeWeb()
        site = target
        offline=false
        root.removeAllViews()
        val view = runCatching { WebView(this) }.getOrElse {
            runtime=WebRuntime.unavailable
            webViewUnavailable(target)
            return
        }
        SiteProfiles.prepare(this,target,view)
        web = view
        root.addView(view)
        view.settings.apply {
            javaScriptEnabled = true
            domStorageEnabled = true
            allowFileAccess = false
            allowContentAccess = false
            mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
            mediaPlaybackRequiresUserGesture = false
        }
        SiteProfiles.manager(target.origin).setAcceptThirdPartyCookies(view,false)
        if(!runtime.offlineAvailable){
            val route=sitePage(target,prefs.getString("route","home").orEmpty())
            AlertDialog.Builder(this).setTitle("当前仅支持网页模式")
                .setMessage("系统 WebView 缺少原生消息能力。离线书架、后台下载和原生播放不可用，已保存的离线内容会保留。浏览器可能需要重新登录。")
                .setPositiveButton("在浏览器打开"){_,_->openBrowser(route)}
                .setNeutralButton("更新 WebView"){_,_->updateWebView()}
                .setNegativeButton("继续网页版",null).show()
        }
        if (runtime.offlineAvailable) {
            WebViewCompat.addWebMessageListener(view,"WackyBooksHost",setOf(target.origin)) { _, msg, origin, main, reply ->
                if (!main || !target.owns(origin) || web !== view) return@addWebMessageListener
                val data = runCatching { JSONObject(msg.data ?: "") }.getOrNull() ?: return@addWebMessageListener
                when (data.optString("type")) {
                    "ready" -> { bridge=reply;client();post("foreground");handleLogin() }
                    "checkUpdate" -> updater.check(target,true)
                    "checkRelease" -> updater.checkRelease(target)
                    "speak" -> foregroundNarration(data)
                    "narrationQueue","narrationBookmark","narrationStop" -> prefs.getString("reader",null)?.let {backgroundNarration(target,it,data)}
                    "exportText" -> actions.export(data)
                    "documents" -> {
                        val reader=prefs.getString("reader",null) ?:return@addWebMessageListener
                        chooseArchive(OfflineShelf(this,target,reader),data.optBoolean("restore"),data.optBoolean("encrypted"))
                    }
                    "reading" -> readerMode(data.optBoolean("value"))
                    "preferences" -> {
                        val edit=prefs.edit()
                        for(name in listOf("volume","awake","lock")) if(data.has(name)) edit.putBoolean(name,data.optBoolean(name))
                        if(data.has("brightness")) edit.putFloat("brightness",readerBrightness(data.optDouble("brightness",-1.0)))
                        edit.apply();LibraryWidget.refresh(this);readerMode(reading);client()
                    }
                    "video" -> startVideo(target,data)
                    "share" -> {
                        val url=Uri.parse(view.url ?: return@addWebMessageListener)
                        val route=url.encodedFragment.orEmpty()
                        if(target.owns(url) && url.path=="/" && route.matches(Regex("read/[0-9]+"))) {
                            val link=Uri.Builder().scheme("wackybooks").authority("read").appendPath(route.substringAfter('/')).appendQueryParameter("site",target.origin).build()
                            val webLink=if(data.optBoolean("httpsLink"))"/open/book/"+route.substringAfter('/') else "/#"+route
                            val text=target.origin+webLink+"\n"+link
                            startActivity(Intent.createChooser(Intent(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_TEXT,text),"分享书库链接"))
                        }
                    }
                    "settings" -> settings()
                    "diagnose" -> {
                        val started=android.os.SystemClock.elapsedRealtime()
                        worker.execute {
                            val result=runCatching {target.json("/api/session",cookie=target.cookie()).optBoolean("authenticated")}
                            val elapsed=android.os.SystemClock.elapsedRealtime()-started
                            val status=result.fold({if(it) "连接正常 · $elapsed 毫秒" else "需要重新登录"},{"连接失败 · "+it.javaClass.simpleName})
                            runOnUiThread {if(view===web) reply.postMessage(JSONObject().put("type","diagnostic").put("status",status).toString())}
                        }
                    }
                    "home" -> moveTaskToBack(true)
                    "audio" -> PlaybackService.dispatch(this,target,data)
                    "oidcResult" -> {
                        val challenge=data.optString("challenge")
                        if(challenge==oidcRedeeming){
                            oidcRedeeming=null
                            if(data.optBoolean("ok"))clearMobileLogin(target.origin)
                            else handleLogin()
                        }
                    }
                    "identity" -> {
                        val key=data.optString("reader")
                        if (key.matches(Regex("[a-f0-9]{32}"))) {
                            if (prefs.getString("reader",null) != key) {prefs.edit().remove("widget").apply();LibraryWidget.refresh(this);stopDownloads();stopService(Intent(this,PlaybackService::class.java));stopService(Intent(this,NarrationService::class.java))}
                            prefs.edit().putString("reader",key).apply()
                            post("subscriptionReady")
                            PlaybackService.online=true
                            PlaybackService.reconnect(target,key)
                            recover()
                            if(checked!=target.origin) {checked=target.origin;updater.check(target,false)}
                            val prefix = "${target.origin}|$key|"
                            for ((_,raw) in pendingAudio.entries(prefix)) {
                                val entry = runCatching { JSONObject(raw) }.getOrNull() ?: continue
                                if (!PlaybackService.ownsPending(target,key,entry.optLong("id"))) {
                                    reply.postMessage(entry.put("type","pendingAudio").toString())
                                }
                            }
                            val shelf=OfflineShelf(this,target,key)
                            shelfWorker.execute {
                                val cookie=target.cookie() ?: return@execute
                                if(runCatching {target.json("/api/session",cookie=cookie).optString("readerKey")}.getOrNull()!=key)return@execute
                                val entries=shelf.list()
                                for (i in 0 until entries.length()) {
                                    val item=entries.getJSONObject(i)
                                    if(item.optString("kind")=="local")continue
                                    val resource=item.getString("key")
                                    runCatching {
                                        if(cookie!=target.cookie() || prefs.getString("reader",null)!=key)return@execute
                                        val p=target.json("/api/progress?kind="+item.getString("kind")+"&id="+item.getLong("id"),cookie=cookie)
                                        val source=shelf.request(item)
                                        val changed=p.optString("ContentVersion")!=item.getJSONObject("record").optString("ContentVersion")
                                        shelf.update(resource,p)
                                        if(changed && source!=null && getSharedPreferences("downloads",0).getBoolean(shelf.scope+"updateFiles",false)) {
                                            DownloadService.control(this,target,key,JSONObject().put("action","enqueue").put("items",org.json.JSONArray().put(source)))
                                        }
                                    }.onFailure { if (it is ResponseError && it.status in listOf(403,404)) shelf.remove(resource) }
                                }
                            }
                        }
                    }
                    "audioSnapshot" -> {
                        val reader=data.optString("reader")
                        if(reader.isBlank() || prefs.getString("reader",null)!=reader)return@addWebMessageListener
                        fun replySnapshot(){
                            if(view!==web || prefs.getString("reader",null)!=reader)return
                            val entries=org.json.JSONArray()
                            for((_,raw) in pendingAudio.entries("${target.origin}|$reader|")) {
                                val entry=runCatching { JSONObject(raw) }.getOrNull() ?: continue
                                if(entry.optJSONObject("data")?.optString("ReaderKey")==reader)entries.put(entry)
                            }
                            reply.postMessage(JSONObject().put("type","audioSnapshot").put("reader",reader)
                                .put("request",data.optString("request")).put("entries",entries).toString())
                        }
                        if(data.optBoolean("readOnly")) {
                            if(data.optBoolean("settle"))PlaybackService.finishWrites(::replySnapshot) else replySnapshot()
                        } else {
                            PlaybackService.dispatch(this,target,JSONObject().put("action","flush").put("reader",reader))
                            PlaybackService.finishWrites(::replySnapshot)
                        }
                    }
                    "retryAudio" -> {
                        val reader=data.optString("reader")
                        val id=data.optLong("id")
                        if(id<0 || reader.isBlank() || reader!=prefs.getString("reader",null))return@addWebMessageListener
                        if(id==0L || PlaybackService.ownsPending(target,reader,id)){
                            PlaybackService.dispatch(this,target,JSONObject().put("action","flush").put("reader",reader))
                        }
                        if(id==0L || !PlaybackService.ownsPending(target,reader,id)){
                            flushTracks(target,reader,OfflineShelf(this,target,reader),view,id.takeIf { it>0 })
                        }
                    }
                    "finishAudio" -> PlaybackService.finishWrites {
                        val reader=data.optString("reader")
                        if(view===web && reader.isNotBlank() && prefs.getString("reader",null)==reader) {
                            if(data.optBoolean("retry"))flushTracks(target,reader,OfflineShelf(this,target,reader),view)
                            shelfWorker.execute {
                                val count=pendingAudio.keys().count {it.startsWith("${target.origin}|$reader|")}
                                runOnUiThread {
                                    if(view===web && prefs.getString("reader",null)==reader) {
                                        reply.postMessage(JSONObject().put("type","audioFinished").put("count",count)
                                            .put("reader",reader).put("request",data.optString("request")).toString())
                                    }
                                }
                            }
                        }
                    }
                    "pendingStored" -> {
                        val reader=prefs.getString("reader",null) ?: return@addWebMessageListener
                        val name="${target.origin}|$reader|${data.optLong("id")}"
                        val raw=pendingAudio.get(name) ?: return@addWebMessageListener
                        if (JSONObject(raw).getJSONObject("data").getString("MutationID")==data.optString("mutation"))
                            pendingAudio.remove(name)
                    }
                    "expired" -> { LegacySiteSessions.forget(this,target.origin);PlaybackService.online=false;stopDownloads();stopService(Intent(this,PlaybackService::class.java));stopService(Intent(this,NarrationService::class.java)) }
                    "confirmed" -> {
                        val reader = prefs.getString("reader",null) ?: return@addWebMessageListener
                        if (reader != data.optString("reader")) return@addWebMessageListener
                        if(data.optString("key")=="book-"+prefs.getString("last-read","")?.substringAfter('/') && data.optString("title").isNotBlank()){
                            val progress=data.optJSONObject("record")?.optInt("Progress",-1) ?: -1
                            val label=data.optString("title").take(16)+if(progress in 0..100)" · $progress%" else ""
                            if(label!=prefs.getString("widget",null)){prefs.edit().putString("widget",label).apply();LibraryWidget.refresh(this)}
                        }
                        shelfWorker.execute {
                            runCatching { OfflineShelf(this,target,reader).update(data.getString("key"), data.getJSONObject("record")) }
                        }
                    }
                    "signout" -> {
                        clearMobileLogin(target.origin)
                        LegacySiteSessions.forget(this,target.origin)
                        PlaybackService.online=false
                        stopDownloads(true)
                        stopService(Intent(this,PlaybackService::class.java));stopService(Intent(this,NarrationService::class.java))
                        val key=prefs.getString("reader",null)
                        prefs.edit().remove("reader").remove("route").remove("last-read").remove("widget").apply();LibraryWidget.refresh(this)
                        if (key!=null) {
                            AlbumSubscriptions.forget(this,OfflineShelf(this,target,key))
                            pendingAudio.keys().filter { it.startsWith("${target.origin}|$key|") }
                                .forEach { pendingAudio.remove(it) }
                            NarrationService.forget(this,target,key)
                            shelfWorker.execute { OfflineShelf(this,target,key).clear(data.optBoolean("keepLocal")) }
                        }
                    }
                    "subscriptions" -> {
                        val reader=data.optString("reader")
                        if(reader!=prefs.getString("reader",null))return@addWebMessageListener
                        val input=data.optJSONArray("albums") ?:return@addWebMessageListener
                        if(input.length()>64)return@addWebMessageListener
                        val shelf=OfflineShelf(this,target,reader)
                        albumWorker.execute {
                            runCatching {
                                AlbumSubscriptions.configured(this,shelf,input)
                                if(data.optBoolean("check"))AlbumSubscriptions.checkAlbums(this,shelf)
                            }.onFailure {
                                runOnUiThread {if(view===web && prefs.getString("reader",null)==reader)toast("订阅检查失败，请稍后重试")}
                            }
                        }
                    }
                    "offline" -> offlineShelf(target)
                    "saveOffline","downloads" -> {
                        val reader=prefs.getString("reader",null) ?: return@addWebMessageListener
                        if(data.optString("type")=="saveOffline") data.put("action","enqueue").put("items",org.json.JSONArray().put(JSONObject(data.toString())))
                        if(data.optString("action")=="pickDirectory"){
                            pickDownloadDirectory(target,reader)
                            return@addWebMessageListener
                        }
                        if(data.optString("action")=="enqueue") {
                            if(Build.VERSION.SDK_INT>=33 && checkSelfPermission(android.Manifest.permission.POST_NOTIFICATIONS)!=android.content.pm.PackageManager.PERMISSION_GRANTED && !prefs.getBoolean("asked",false)) {
                                prefs.edit().putBoolean("asked",true).apply();requestPermissions(arrayOf(android.Manifest.permission.POST_NOTIFICATIONS),43)
                            }
                            if(data.optJSONArray("items")?.optJSONObject(0)?.optBoolean("automatic")!=true)toast("已加入下载队列，可在“下载与同步”查看")
                        }
                        runCatching {DownloadService.control(this,target,reader,data)}.onFailure {toast("无法启动下载，请稍后重试")}
                        worker.execute {
                            val state=DownloadService.state(this,OfflineShelf(this,target,reader)).toString()
                            runOnUiThread { if(view===web && prefs.getString("reader",null)==reader) reply.postMessage(state) }
                        }
                    }
                }
            }
        }
        view.webViewClient = object : WebViewClient() {
            override fun shouldOverrideUrlLoading(v: WebView, req: WebResourceRequest): Boolean {
                val uri=req.url
                if (target.owns(uri) && uri.path=="/api/oidc/login" && req.isForMainFrame) {
                    if (mobileOIDC && bridge != null) startOIDC(target) else external(uri)
                    return true
                }
                if (target.owns(uri)) return false
                if (req.isForMainFrame && uri.scheme in listOf("https","http")) external(uri)
                return req.isForMainFrame || uri.scheme !in listOf("about","blob","data")
            }
            override fun shouldInterceptRequest(v: WebView, req: WebResourceRequest): WebResourceResponse? {
                if (req.url.scheme in listOf("http","https") && !target.owns(req.url))
                    return WebResourceResponse("text/plain","UTF-8",ByteArrayInputStream(byteArrayOf()))
                return null
            }
            override fun onReceivedError(v: WebView, req: WebResourceRequest, e: WebResourceError) {
                if (req.isForMainFrame && web === v) settings("连接中断，请重试或切换服务器。")
            }
            override fun doUpdateVisitedHistory(v: WebView,url: String,reload: Boolean) {
                val uri=Uri.parse(url)
                if (target.owns(uri) && uri.path=="/") {
                    val route=uri.encodedFragment.orEmpty()
                    val edit=prefs.edit().putString("route",route)
                    if(route.matches(Regex("read/[0-9]+")))edit.putString("last-read",route)
                    edit.apply()
                }
            }
            override fun onPageFinished(v: WebView,url: String) { SiteProfiles.manager(target.origin).flush() }
            override fun onRenderProcessGone(v: WebView,detail: RenderProcessGoneDetail):Boolean {
                if (web === v) settings("阅读页面已关闭，请重新连接。")
                return true
            }
        }
        view.webChromeClient=object: WebChromeClient() {
            override fun onShowFileChooser(webView:WebView,callback:ValueCallback<Array<Uri>>,params:FileChooserParams):Boolean {
                return chooseFile(webView,callback,params.acceptTypes)
            }
            override fun onShowCustomView(v: View, callback: CustomViewCallback) {
                custom=v; fullCallback=callback
                root.addView(v,-1,-1)
                WindowCompat.getInsetsController(window,root).hide(WindowInsetsCompat.Type.systemBars())
            }
            override fun onHideCustomView() = exitFull()
        }
        view.setDownloadListener { url,_,disposition,mime,_ ->
            val uri=Uri.parse(url)
            if (!target.owns(uri) || !uri.path.orEmpty().matches(Regex("/api/(book/[0-9]+/(download|file)|audio/file|android/apk|annotations/export)"))) {
                toast("仅支持本站的原文件、笔记和 Android 安装包下载"); return@setDownloadListener
            }
            download=Triple(target,uri,if(uri.path=="/api/annotations/export")prefs.getString("reader",null) else null)
            startActivityForResult(Intent(Intent.ACTION_CREATE_DOCUMENT).apply {
                addCategory(Intent.CATEGORY_OPENABLE)
                type=mime ?: "application/octet-stream"
                putExtra(Intent.EXTRA_TITLE,URLUtil.guessFileName(url,disposition,mime))
            },42)
        }
        view.loadUrl(sitePage(target,prefs.getString("route","home").orEmpty()).toString())
    }

    private var importTarget: Pair<Site,String>?=null

    private fun importLocal(target:Site,reader:String,uri:Uri,mime:String?) {
        if(uri.scheme!="content" || uri.authority==packageName+".updates")return
        fun active()=!isDestroyed && prefs.getString("reader",null)==reader && prefs.getString("origin",null)==target.origin
        shelfWorker.execute {
            val result=runCatching {
                check(active())
                val field=android.provider.OpenableColumns.DISPLAY_NAME
                val name=contentResolver.query(uri,arrayOf(field),null,null,null)?.use { if(it.moveToFirst()) it.getString(0) else null }
                val format=LocalFormats.resolve(name,mime ?: contentResolver.getType(uri))
                if(format==null) "不支持此文件格式"
                else {
                    OfflineShelf(this,target,reader).importDocument(uri,name?.take(180) ?: "本地文件.$format",format)
                    null
                }
            }
            runOnUiThread {if(active()) {
                val message=result.getOrElse { "导入失败，请检查文件大小、访问权限和剩余空间" }
                if(message!=null)toast(message) else toast("已导入到离线书架")
                if(message==null){if(offline)post("refresh") else offlineShelf(target)}
                else if(web==null)settings()
            }}
        }
    }

    @SuppressLint("SetJavaScriptEnabled")
    private fun offlineShelf(target:Site) {
        val key=prefs.getString("reader",null) ?: return toast("请先登录")
        if(!runtime.offlineAvailable){
            if(web==null)settings("离线书架需要支持原生消息的系统 WebView，离线内容会保留。",
                sitePage(target,prefs.getString("route","home").orEmpty()))
            else toast("离线书架需要更新系统 WebView")
            return
        }
        val shelf=OfflineShelf(this,target,key)
        request++
        disposeWeb()
        site=target
        PlaybackService.online=false
        offline=true
        root.removeAllViews()
        val view=runCatching {WebView(this)}.getOrElse {
            runtime=WebRuntime.unavailable
            webViewUnavailable(target)
            return
        }
        SiteProfiles.prepare(this,target,view)
        web=view
        root.addView(view)
        view.settings.apply {
            javaScriptEnabled=true
            domStorageEnabled=true
            allowFileAccess=false
            allowContentAccess=false
            blockNetworkLoads=true
            mediaPlaybackRequiresUserGesture=false
        }
        view.webChromeClient=object:WebChromeClient(){
            override fun onShowFileChooser(webView:WebView,callback:ValueCallback<Array<Uri>>,params:FileChooserParams)=chooseFile(webView,callback,params.acceptTypes)
        }
        view.webViewClient=object:WebViewClient() {
            override fun shouldInterceptRequest(v:WebView,r:WebResourceRequest)=shelf.response(r)
            override fun shouldOverrideUrlLoading(v:WebView,r:WebResourceRequest)=r.isForMainFrame || !target.owns(r.url) && r.url.scheme !in listOf("about","blob","data")
        }
        WebViewCompat.addWebMessageListener(view,"OfflineHost",setOf(target.origin)) { _,msg,origin,main,reply ->
            if (!main || !target.owns(origin) || view!==web) return@addWebMessageListener
            bridge=reply
            val d=runCatching { JSONObject(msg.data ?: "") }.getOrNull() ?: return@addWebMessageListener
            when(d.optString("action")) {
                "online" -> { disposeWeb(); settings(); probe(target,true) }
                "importLocal" -> if(!locked && importTarget==null) {
                    importTarget=target to key
                    val picker=Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*")
                    runCatching { startActivityForResult(picker,55) }.onFailure {importTarget=null;toast("无法打开文件选择器")}
                }
                "speak" -> foregroundNarration(d)
                "narrationQueue","narrationBookmark","narrationStop" -> backgroundNarration(target,key,d)
                "exportText" -> actions.export(d)
                "reading" -> readerMode(d.optBoolean("value"))
                "readingBrightness" -> {
                    prefs.edit().putFloat("brightness",readerBrightness(d.optDouble("value",-1.0))).apply()
                    readerMode(reading)
                }
                "flushTracks" -> flushTracks(target,key,shelf,view)
                "resolveTrack" -> {
                    val id=d.optLong("id")
                    val mutation=d.optString("mutation")
                    val name="${target.origin}|$key|$id"
                    shelfWorker.execute {
                        val ok=runCatching {
                            check(id>0 && prefs.getString("reader",null)==key && prefs.getString("origin",null)==target.origin)
                            check(!PlaybackService.ownsPending(target,key,id))
                            val entry=JSONObject(requireNotNull(pendingAudio.get(name)))
                            val body=entry.getJSONObject("data")
                            val remote=entry.getJSONObject("conflict")
                            check(body.optString("MutationID")==mutation && remote.optLong("Revision")==d.optLong("revision"))
                            if(d.optBoolean("keep")){
                                check(body.getString("ContentVersion")==remote.getString("ContentVersion"))
                                body.put("BaseRevision",remote.getLong("Revision")).put("MutationID",java.util.UUID.randomUUID().toString())
                                entry.remove("conflict");entry.remove("parent")
                                check(pendingAudio.set(name,entry.toString(),durable=true))
                            } else {
                                val version=shelf.entry("track-$id")?.getJSONObject("record")?.optString("ContentVersion")
                                check(body.getString("ContentVersion")==remote.getString("ContentVersion") ||
                                    version==remote.getString("ContentVersion") && version==d.optString("version"))
                                check(pendingAudio.remove(name,durable=true))
                            }
                        }.isSuccess
                        runOnUiThread {if(view===web){
                            post("trackResolved",JSONObject().put("id",id).put("mutation",mutation).put("ok",ok))
                            if(!d.has("version"))post("refresh")
                        }}
                    }
                }
                "pull" -> {
                    val id=d.optLong("id");val kind=d.optString("kind")
                    if(id<=0 || kind !in listOf("book","track"))return@addWebMessageListener
                    val cookie=target.cookie()
                    shelfWorker.execute {
                        val result=runCatching {
                            check(cookie!=null && prefs.getString("reader",null)==key && cookie==target.cookie())
                            val session=target.json("/api/session",cookie=cookie)
                            check(session.optString("readerKey")==key)
                            val item = if (session.optInt("offlineSync") >= 2) {
                                target.json("/api/offline/item?kind=$kind&id=$id", cookie=cookie)
                            } else {
                                check(session.optInt("progressProtocol") >= 1)
                                JSONObject()
                            }
                            check(item.optString("reader",key)==key)
                            val latest=item.optJSONObject("progress") ?: target.json("/api/progress?kind=$kind&id=$id",cookie=cookie)
                            val version=latest.getString("ContentVersion")
                            check(cookie==target.cookie() && prefs.getString("reader",null)==key)
                            check(item.optString("version",version)==version)
                            shelf.update("$kind-$id",latest)
                            item.put("reader",key).put("version",version).put("progress",latest)
                        }.getOrNull()
                        val answer=JSONObject().put("action","pulled").put("request",d.optLong("request")).put("key","$kind-$id").put("record",result)
                        runOnUiThread {if(view===web)reply.postMessage(answer.toString())}
                    }
                }
                "sync" -> {
                    val payload=d.optJSONObject("data") ?: return@addWebMessageListener
                    val id=payload.optLong("ID")
                    if(id<=0 || payload.optString("ReaderKey")!=key) return@addWebMessageListener
                    val path=when {
                        payload.optBoolean("Collection") && payload.optString("Kind") in listOf("book","track")->"/api/offline/item?kind="+payload.getString("Kind")+"&id=$id"
                        payload.has("Visit")->"/api/offline/time"
                        payload.has("UID")->"/api/annotations?id=$id"
                        else->"/api/reading?sync=1"
                    }
                    val cookie=target.cookie()
                    worker.execute {
                        val result=runCatching {
                            check(cookie!=null && prefs.getString("reader",null)==key && cookie==target.cookie())
                            val session=target.json("/api/session",cookie=cookie)
                            check(session.optString("readerKey")==key)
                            if(payload.optJSONObject("ListMembership")?.length()?.let{it>0}==true && !session.optBoolean("offlineLists")){
                                return@runCatching JSONObject().put("error","当前服务不支持同步自定义收藏清单")
                            }
                            val record=target.json(path,payload,cookie=cookie)
                            if(record.has("Revision"))shelf.update("book-$id",record)
                            if(record.optJSONObject("current")?.has("ContentVersion")==true && !payload.has("UID"))shelf.update("book-$id",record.getJSONObject("current"))
                            record
                        }.getOrNull()
                        val answer=JSONObject().put("action","synced").put("request",d.optString("request")).put("key",d.optString("key")).put("record",result)
                        runOnUiThread {if(view===web)reply.postMessage(answer.toString())}
                    }
                }
                "video" -> startVideo(target,d,shelf)
                "compatibleVideo" -> {
                    val name=d.optString("key");val request=d.optString("request")
                    if(!name.matches(Regex("book-[0-9]+")) || request.length !in 8..80)return@addWebMessageListener
                    shelfWorker.execute {
                        val result=JSONObject().put("action","compatibleVideo").put("key",name).put("request",request)
                        val source=shelf.compatibleVideoRequest(name)
                        val item=shelf.savedEntry(name)
                        if(source==null||item==null)result.put("status","missing")
                        else if(d.optBoolean("enqueue")) {
                            val existing=DownloadService.task(this,shelf,name)
                            if(existing!=null && !existing.optBoolean("convert")) {
                                result.put("status","failed").put("error","请先在下载与同步中处理此书已有的原文件任务。")
                            }else{
                                val command=if(existing==null)JSONObject().put("action","enqueue")
                                    .put("items",org.json.JSONArray().put(source))
                                else JSONObject().put("action","retry").put("key",name)
                                val added=runCatching{DownloadService.control(this,target,key,command)}.isSuccess
                                result.put("status",if(added)"queued" else "failed")
                            }
                        } else {
                            val task=DownloadService.task(this,shelf,name)
                            val replacement=item.optLong("saved")!=d.optLong("saved") && item.optString("format")=="mp4" &&
                                item.optJSONObject("source")?.optBoolean("convert")==true
                            result.put("status",if(replacement)"ready" else task?.optString("state") ?: "missing")
                            if(replacement)result.put("item",item)
                            if(task!=null)result.put("error",task.optString("error"))
                        }
                        runOnUiThread {if(view===web && prefs.getString("reader",null)==key)reply.postMessage(result.toString())}
                    }
                }
                "audio" -> d.optJSONObject("command")?.let { PlaybackService.dispatch(this,target,it.put("reader",key).put("local",true)) }
                "associate" -> {
                    val local=d.optString("key");val id=d.optLong("id")
                    if(id<=0 || !local.matches(Regex("local-[0-9]+")))return@addWebMessageListener
                    shelfWorker.execute {
                        val match=runCatching {DownloadService.exclusive(shelf,"book-$id"){shelf.associate(local,id)}}.getOrNull()
                        runOnUiThread {
                            if(view===web && prefs.getString("reader",null)==key){
                                if(match==null)toast("无法关联，请检查网络、文件内容和图书编号，或等待下载完成")
                                else reply.postMessage(JSONObject().put("action","associated").put("key",local).put("entry",match).toString())
                            }
                        }
                    }
                }
                "maintain" -> {
                    val keys=d.optJSONArray("keys") ?:return@addWebMessageListener
                    val encrypt=d.optBoolean("encrypt")
                    val request=d.optString("request")
                    if(keys.length()>500)return@addWebMessageListener
                    fun active()=view===web && prefs.getString("reader",null)==key && prefs.getString("origin",null)==target.origin
                    shelfWorker.execute {
                        val results=JSONObject()
                        for(i in 0 until keys.length()){
                            if(!active())break
                            val name=keys.optString(i)
                            if(!name.matches(Regex("(book|track|local)-[0-9]+")))continue
                            val status=runCatching {
                                DownloadService.exclusive(shelf,name) {
                                    if(encrypt){
                                        shelf.encryptExisting(name,::active)
                                        "encrypted"
                                    }else shelf.verify(name,::active)
                                }
                            }.getOrDefault("failed")
                            results.put(name,status)
                        }
                        runOnUiThread {if(active())post("maintained",JSONObject().put("results",results).put("request",request))}
                    }
                }
                "moveStorage" -> {
                    val entries=d.optJSONArray("entries") ?:return@addWebMessageListener
                    val destination=d.optString("destination")
                    val request=d.optString("request")
                    if(entries.length()>500 || request.length !in 8..80)return@addWebMessageListener
                    fun active()=view===web && prefs.getString("reader",null)==key && prefs.getString("origin",null)==target.origin
                    shelfWorker.execute {
                        val results=JSONObject()
                        for(i in 0 until entries.length()) {
                            if(!active())break
                            val entry=entries.optJSONObject(i) ?:continue
                            val name=entry.optString("key")
                            if(!name.matches(Regex("(book|track)-[1-9][0-9]*")))continue
                            fun movable():Boolean {
                                val track=name.takeIf {it.startsWith("track-")}?.substringAfter('-')?.toLongOrNull()
                                return active() && DownloadService.task(this,shelf,name)==null &&
                                    (track==null || !PlaybackService.ownsPending(target,key,track))
                            }
                            val status=runCatching {
                                if(!movable())"busy"
                                else DownloadService.exclusive(shelf,name){shelf.relocate(name,destination,entry.optLong("saved"),::movable)}
                            }.getOrDefault("busyOrFailed")
                            results.put(name,status)
                        }
                        runOnUiThread {if(active())post("storageMoved",JSONObject().put("request",request).put("results",results))}
                    }
                }
                "cleanStorage" -> {
                    val entries=d.optJSONArray("entries") ?:return@addWebMessageListener
                    if(entries.length()>500)return@addWebMessageListener
                    shelfWorker.execute {
                        var removed=0
                        for(i in 0 until entries.length()){
                            if(view!==web || prefs.getString("reader",null)!=key)break
                            val row=entries.optJSONObject(i) ?:continue
                            val name=row.optString("key")
                            if(!name.matches(Regex("(book|track)-[0-9]+")))continue
                            val track=name.removePrefix("track-").toLongOrNull()
                            if(DownloadService.cleanCopy(this,shelf,name,row.optLong("saved")){
                                    track!=null && (PlaybackService.ownsPending(target,key,track) ||
                                        pendingAudio.contains("${target.origin}|$key|$track"))
                                })removed++
                        }
                        runOnUiThread {if(view===web)post("storageCleaned",JSONObject().put("removed",removed).put("requested",entries.length()))}
                    }
                }
                "batch" -> {
                    val ids=d.optJSONArray("keys") ?: return@addWebMessageListener
                    shelfWorker.execute {
                        val requests=org.json.JSONArray()
                        for(i in 0 until ids.length()) {
                            val name=ids.optString(i)
                            if(!name.matches(Regex("(book|track)-[0-9]+")))continue
                            if(d.optBoolean("remove")) {
                                if(!PlaybackService.ownsPending(target,key,name.removePrefix("track-").toLongOrNull() ?: -1))shelf.remove(name)
                            }
                            else shelf.savedEntry(name)?.let(shelf::request)?.let { requests.put(it) }
                        }
                        if(requests.length()>0)runCatching { DownloadService.control(this,target,key,JSONObject().put("action","enqueue").put("items",requests)) }
                        runOnUiThread { if(view===web) {if(requests.length()>0)toast("已加入下载队列");post("refresh")} }
                    }
                }
                "remove","list" -> shelfWorker.execute {
                    if (d.optString("action")=="remove") shelf.remove(d.optString("key"))
                    val items=shelf.list(includeMissing=true)
                    for(i in 0 until items.length()) {
                        val e=items.getJSONObject(i)
                        if(e.optString("kind")=="track") pendingAudio.get("${target.origin}|$key|"+e.optLong("id"))?.let {
                            val pending=JSONObject(it)
                            e.put("pending",pending.optJSONObject("data"))
                            if(!PlaybackService.ownsPending(target,key,e.optLong("id")))e.put("conflict",pending.optJSONObject("conflict"))
                        }
                    }
                    val result=shelf.storageUsage(items).put("items",items).put("reader",key).put("brightness",prefs.getFloat("brightness",-1f).toDouble()).put("afterClean",d.optBoolean("afterClean")).toString()
                    runOnUiThread { if (view===web) reply.postMessage(result) }
                }
            }
        }
        view.loadUrl(target.origin+"/offline.html")
    }

    private val syncingTracks=java.util.concurrent.atomic.AtomicBoolean()
    private fun flushTracks(target:Site,key:String,shelf:OfflineShelf,view:WebView,only:Long?=null){
        val cookie=target.cookie() ?:return
        val prefix="${target.origin}|$key|"
        if(!pendingAudio.keys().any{it.startsWith(prefix)})return
        if(only==null && !syncingTracks.compareAndSet(false,true))return
        shelfWorker.execute {
            try {
                if(runCatching {target.json("/api/session",cookie=cookie).optString("readerKey")}.getOrNull()!=key)return@execute
                for((name,raw) in pendingAudio.entries(prefix)){
                    val id=name.removePrefix(prefix).toLongOrNull() ?: continue
                    if(only!=null && id!=only)continue
                    if(PlaybackService.ownsPending(target,key,id))continue
                    if(cookie!=target.cookie() || prefs.getString("reader",null)!=key)return@execute
                    runCatching {
                        val entry=JSONObject(raw);val body=entry.getJSONObject("data")
                        check(body.getString("ReaderKey")==key && entry.getLong("id")==id)
                        if(entry.has("conflict")){
                            val remote=entry.getJSONObject("conflict")
                            if(remote.getString("ContentVersion")==body.getString("ContentVersion"))return@runCatching
                            val latest=target.json("/api/progress?kind=track&id=$id",cookie=cookie)
                            if(!PlaybackService.ownsPending(target,key,id) && pendingAudio.get(name)==raw){
                                shelf.update("track-$id",latest)
                                pendingAudio.set(name,entry.put("conflict",latest).toString())
                                runOnUiThread {if(view===web)post("trackConflict",entry)}
                            }
                            return@runCatching
                        }
                        if(entry.has("parent")){
                            val latest=target.json("/api/progress?kind=track&id=$id",cookie=cookie)
                            if(latest.optString("MutationID")==entry.getString("parent"))body.put("BaseRevision",latest.getLong("Revision"))
                        }
                        if(PlaybackService.ownsPending(target,key,id) || pendingAudio.get(name)!=raw)return@runCatching
                        val p=target.json("/api/audio/progress?sync=1&id=$id",body,cookie=cookie)
                        val remote=p.optJSONObject("current")
                        if(remote!=null){
                            if(pendingAudio.get(name)==raw && !PlaybackService.ownsPending(target,key,id)){
                                shelf.update("track-$id",remote)
                                pendingAudio.set(name,entry.put("conflict",remote).toString())
                                runOnUiThread {if(view===web)post("trackConflict",entry)}
                            }
                            return@runCatching
                        }
                        check(p.has("Revision"))
                        shelf.update("track-$id",p)
                        if(pendingAudio.get(name)==raw && !PlaybackService.ownsPending(target,key,id)){
                            pendingAudio.remove(name)
                            runOnUiThread {if(view===web)post("trackSynced",JSONObject().put("id",id).put("record",p)
                                .put("reader",key).put("title",entry.optString("title")))}
                        }
                    }.onFailure { failure ->
                        if(pendingAudio.get(name)==raw && !PlaybackService.ownsPending(target,key,id)){
                            val entry=runCatching { JSONObject(raw) }.getOrNull() ?: return@onFailure
                            val message=when ((failure as? ResponseError)?.status) {
                                401 -> "登录已过期"
                                403,404 -> "曲目不可访问"
                                else -> "同步失败，等待重试"
                            }
                            pendingAudio.set(name,entry.put("error",message).toString())
                        }
                    }
                }
            }finally{if(only==null)syncingTracks.set(false)}
        }
    }

    private fun clearMobileLogin(origin:String){
        if(oidcPending?.origin==origin)oidcPending=null
        oidcRedeeming=null;oidcDialog?.dismiss();oidcDialog=null;incoming=null
        MobileLoginState.forget(this,origin)
    }
    private fun startOIDC(target: Site) {
        val verifier=java.util.UUID.randomUUID().toString()+java.util.UUID.randomUUID()
        val pending=MobileLoginState.Pending(target.origin,verifier,System.currentTimeMillis())
        clearMobileLogin(target.origin)
        oidcPending=pending
        MobileLoginState.save(this,pending)
        val uri=Uri.parse(target.origin+"/api/oidc/login?mobile="+pending.challenge)
        runCatching { CustomTabsIntent.Builder().build().launchUrl(this,uri) }.onFailure {
            clearMobileLogin(target.origin);toast("请安装浏览器后重试")
        }
    }
    private fun external(uri: Uri) {
        runCatching { startActivity(Intent(Intent.ACTION_VIEW,uri)) }.onFailure { toast("无法打开外部浏览器") }
    }
    @Suppress("DEPRECATION")
    internal fun pickDownloadDirectory(target:Site,reader:String,initial:Uri?=null) {
        val flags=Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION or
            Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION or Intent.FLAG_GRANT_PREFIX_URI_PERMISSION
        directoryTarget=target to reader
        val intent=Intent(Intent.ACTION_OPEN_DOCUMENT_TREE).addFlags(flags)
        if(initial!=null)intent.putExtra(android.provider.DocumentsContract.EXTRA_INITIAL_URI,initial)
        runCatching {startActivityForResult(intent,56)}
            .onFailure {directoryTarget=null;toast("系统文件管理器不可用")}
    }
    private fun backupPassword(creating:Boolean,accepted:(CharArray)->Unit) {
        fun input(title:String)=EditText(this).apply {
            hint=title;contentDescription=title
            inputType=InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_PASSWORD
            filters=arrayOf(android.text.InputFilter.LengthFilter(128))
        }
        val password=input("备份密码")
        val repeat=if(creating)input("重复密码") else null
        val form=LinearLayout(this).apply {
            orientation=LinearLayout.VERTICAL
            val inset=resources.displayMetrics.density.times(24).toInt()
            setPadding(inset,0,inset,0)
            addView(password);repeat?.let {addView(it)}
        }
        val dialog=AlertDialog.Builder(this).setTitle(if(creating)"设置备份密码" else "输入备份密码").setView(form)
            .setMessage(if(creating)"密码至少 10 个字符。忘记密码后无法恢复备份。" else "仅用于解密本次选择的备份。")
            .setNegativeButton("取消",null).setPositiveButton("确定",null).create()
        dialog.setOnDismissListener {password.text.clear();repeat?.text?.clear()}
        dialog.show()
        dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener {
            if(password.length()==0 || creating && (password.length()<10 || !android.text.TextUtils.equals(password.text,repeat?.text))) {
                password.error=if(creating)"请输入两次相同的密码，至少 10 个字符" else "请输入密码"
                return@setOnClickListener
            }
            val secret=CharArray(password.length()){password.text[it]}
            dialog.dismiss();accepted(secret)
        }
    }
    @Suppress("DEPRECATION")
    private fun chooseArchive(shelf:OfflineShelf,restore:Boolean,encrypted:Boolean) {
        fun pick(secret:CharArray?){
            if(!DownloadService.active(this,shelf.site,shelf.reader)){secret?.fill('\u0000');return}
            archive?.password?.fill('\u0000')
            archive=ArchiveRequest(shelf,secret)
            val intent=Intent(if(restore)Intent.ACTION_OPEN_DOCUMENT else Intent.ACTION_CREATE_DOCUMENT)
                .addCategory(Intent.CATEGORY_OPENABLE)
                .setType(if(restore)"*/*" else if(secret==null)"application/zip" else "application/octet-stream")
            if(!restore)intent.putExtra(Intent.EXTRA_TITLE,if(secret==null)"WackyBooks-documents.zip" else "WackyBooks-documents.wbd")
            runCatching {startActivityForResult(intent,if(restore)54 else 53)}.onFailure {
                archive=null;secret?.fill('\u0000');toast("无法打开文件选择器")
            }
        }
        when {
            restore -> AlertDialog.Builder(this).setTitle("恢复导入文档").setMessage("可选择加密备份或原有 ZIP，仅补回同一站点和账号的缺失文档。")
                .setNegativeButton("取消",null).setPositiveButton("选择文件"){_,_->pick(null)}.show()
            encrypted -> backupPassword(true,::pick)
            else -> AlertDialog.Builder(this).setTitle("备份导入文档").setMessage("原件将保存为明文 ZIP。阅读位置和笔记请另行备份。")
                .setNegativeButton("取消",null).setPositiveButton("选择文件"){_,_->pick(null)}.show()
        }
    }
    private fun restoreArchive(shelf:OfflineShelf,uri:Uri,password:CharArray?=null) {
        fun active()=!isDestroyed && DownloadService.active(this,shelf.site,shelf.reader)
        shelfWorker.execute {
            val result=runCatching {
                check(active())
                val archive=DocumentArchive(shelf)
                requireNotNull(contentResolver.openInputStream(uri)).buffered().use {stream->
                    val sealed=BackupFiles.isEncrypted(stream)
                    when {
                        sealed && password==null -> null
                        sealed -> BackupFiles.restore(stream,requireNotNull(password),cacheDir,archive,::active)
                        password==null -> archive.read(stream,::active)
                        else -> throw java.io.IOException("不是加密备份")
                    }
                }
            }
            password?.fill('\u0000')
            runOnUiThread {if(active()){
                result.fold({ count->
                    if(count==null)backupPassword(false){restoreArchive(shelf,uri,it)}
                    else toast("已恢复 $count 份文档，已有文件已跳过")
                },{
                    toast(if(password==null)"恢复失败，请检查文件格式、账号和可用空间" else "恢复失败，请检查备份密码、文件、账号和可用空间")
                })
            }}
        }
    }
    @Deprecated("Android document picker")
    override fun onActivityResult(code: Int,result: Int,data: Intent?) {
        super.onActivityResult(code,result,data)
        if(code==56){
            val (target,reader)=directoryTarget ?:return
            directoryTarget=null
            val uri=data?.data?.takeIf {result==RESULT_OK && it.scheme=="content"} ?:return
            worker.execute {
                fun active()=DownloadService.active(this,target,reader)
                if(!active())return@execute
                val saved=runCatching {
                    val flags=data.flags and (Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION)
                    contentResolver.takePersistableUriPermission(uri,flags)
                    check(active())
                    OfflineShelf(this,target,reader).selectDirectory(uri)
                }.isSuccess
                if(saved)DownloadService.schedule(this,1000)
                runOnUiThread {if(!isDestroyed && active())toast(if(saved)"已选择下载目录" else "无法授权此目录，请选择可读写的本机目录")}
            }
            return
        }
        if(code==55){
            val (target,reader)=importTarget ?: return
            importTarget=null
            val uri=data?.data?.takeIf {result==RESULT_OK} ?: return
            importLocal(target,reader,uri,data.type)
            return
        }
        if(code==53 || code==54){
            val request=archive ?:return
            archive=null
            val (shelf,secret)=request
            val uri=data?.data?.takeIf {result==RESULT_OK && it.scheme=="content" && it.authority!=packageName+".updates"}
            fun active()=!isDestroyed && DownloadService.active(this,shelf.site,shelf.reader)
            if(uri==null || !active()){secret?.fill('\u0000');return}
            if(code==54){restoreArchive(shelf,uri);return}
            toast("正在备份文档，请保持应用打开")
            shelfWorker.execute {
                val count=runCatching {
                    check(active())
                    val records=DocumentArchive(shelf)
                    requireNotNull(contentResolver.openOutputStream(uri,"wt")).use {stream->
                        if(secret==null)records.write(stream)
                        else BackupFiles.encrypt(stream,secret).use(records::write)
                    }
                }.getOrNull()
                secret?.fill('\u0000')
                runOnUiThread {if(active())toast(if(count==null)"备份失败，请检查导入文档和可用空间" else "已备份 $count 份文档")}
            }
            return
        }
        if(code==52){
            val uri=data?.data?.takeIf {result==RESULT_OK && it.scheme=="content" && it.authority!=packageName+".updates"}
            fileCallback?.onReceiveValue(uri?.let {arrayOf(it)});fileCallback=null;return
        }
        if(code==51){actions.saved(result,data);return}
        if(code==44) {authenticating=false;if(result==RESULT_OK)unlocked() else finish();return}
        if(code!=42)return
        val (target,source,reader)=download ?: return
        download=null
        if (result!=RESULT_OK || target!==site) return
        if(source.path=="/api/annotations/export" && (reader==null || reader!=prefs.getString("reader",null)))return toast("请重新打开笔记导出")
        val destination=data?.data ?: return
        val cookie=target.cookie() ?: return toast("请重新登录")
        worker.execute {
            val ok=runCatching {
                if(reader!=null)check(target.json("/api/session",cookie=cookie).optString("readerKey")==reader)
                val c=target.connect(source.encodedPath!! + (source.encodedQuery?.let { "?$it" } ?: ""),cookie)
                try {
                    check(c.responseCode==200)
                    c.inputStream.use { input -> requireNotNull(contentResolver.openOutputStream(destination)).use { input.copyTo(it) } }
                } finally { c.disconnect() }
            }.isSuccess
            runOnUiThread { toast(if (ok) "已保存到所选位置" else "下载失败，请检查网络和权限") }
        }
    }
    private fun exitFull() {
        val v=custom ?: return
        custom=null
        root.removeView(v)
        fullCallback?.onCustomViewHidden()
        fullCallback=null
        WindowCompat.getInsetsController(window,root).show(WindowInsetsCompat.Type.systemBars())
    }
    private fun foregroundNarration(data:JSONObject) {
        if(data.optString("text").isNotBlank())stopService(Intent(this,NarrationService::class.java))
        actions.speak(data)
    }
    private fun backgroundNarration(target:Site,reader:String,data:JSONObject) {
        if(!DownloadService.active(this,target,reader))return
        when(data.optString("action",data.optString("type"))){
            "narrationStop" -> stopService(Intent(this,NarrationService::class.java))
            "narrationBookmark" -> {
                val request=data.optString("request")
                if(request.length !in 8..80)return
                val bookmark=NarrationService.bookmark(this,target,reader,data.optString("key"),data.optString("version"))
                post("narrationBookmark",JSONObject().put("request",request).put("cursor",bookmark ?: JSONObject.NULL))
            }
            "narrationQueue" -> runCatching {
                actions.stop()
                NarrationService.submit(this,target,reader,data)
            }.onFailure {toast("无法开始后台朗读，请保持应用在前台并重试")}
        }
    }
    private fun post(type: String,data:JSONObject=JSONObject()) {
        if (!runtime.offlineAvailable) return
        if (!offline) bridge?.postMessage(data.put("type",type).toString())
        else bridge?.postMessage(data.put("action",if (type=="background") "pause" else type).toString())
    }
    private fun back() {
        when {
            video!=null -> closeVideo()
            custom!=null -> exitFull()
            bridge!=null -> post("back")
            web?.canGoBack()==true -> web?.goBack()
            web!=null -> settings()
            else -> finish()
        }
    }
    // API 33+ uses the OnBackInvokedDispatcher registered in onCreate.
    @SuppressLint("GestureBackNavigation")
    @Deprecated("Android 12 and earlier")
    override fun onBackPressed() = back()
    override fun onResume() {
        super.onResume()
        unlock();updater.resume();recover()
        PlaybackService.observer = { origin, event -> if ( site?.origin==origin && runtime.offlineAvailable) bridge?.postMessage(event) }
        web?.onResume()
        post("foreground")
        handleLogin()
    }
    private fun handleLogin(){
        if(bridge==null || offline || isFinishing || locked || oidcRedeeming!=null)return
        val target=site ?: return
        val pending=oidcPending?.takeIf {it.origin==target.origin && it.fresh()} ?: MobileLoginState.load(this,target.origin)
        if(pending==null){if(incoming!=null){incoming=null;toast("本机登录请求已过期，请重新发起登录")};return}
        oidcPending=pending
        fun redeem(code:String){
            if(!pending.fresh() || site?.origin!=pending.origin || !MobileLoginState.validCode.matches(code))return
            oidcRedeeming=pending.challenge
            post("redeem",JSONObject().put("verifier",pending.verifier).put("code",code).put("challenge",pending.challenge))
        }
        val code=pending.code(incoming)
        incoming=null
        if(code!=null){oidcDialog?.dismiss();redeem(code);return}
        if(oidcDialog?.isShowing==true)return
        val input=EditText(this).apply { hint="8 位验证码"; isSingleLine=true }
        val dialog=AlertDialog.Builder(this).setTitle("完成单点登录").setView(input)
            .setNegativeButton("取消登录"){_,_->clearMobileLogin(target.origin)}
            .setNeutralButton("稍后输入",null).setPositiveButton("登录",null).create()
        oidcDialog=dialog
        dialog.setOnDismissListener {if(oidcDialog===dialog)oidcDialog=null}
        dialog.show()
        dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener {
            val text=input.text.toString().trim()
            if(!MobileLoginState.validCode.matches(text)){input.error="请输入浏览器显示的 8 位验证码";return@setOnClickListener}
            if(!pending.fresh()){clearMobileLogin(target.origin);toast("登录请求已过期，请重新发起登录");return@setOnClickListener}
            dialog.dismiss();redeem(text)
        }
    }
    override fun onPause() {
        if(isInPictureInPictureMode) video?.checkpoint() else video?.pause()
        post("background")
        PlaybackService.observer=null
        if(web!=null)site?.let {SiteProfiles.manager(it.origin).flush()}
        super.onPause()
    }
    private fun disposeWeb() {
        oidcDialog?.dismiss();oidcDialog=null;oidcRedeeming=null
        actions.stop();fileCallback?.onReceiveValue(null);fileCallback=null
        closeVideo()
        readerMode(false)
        bridge=null
        web?.let { root.removeView(it); it.stopLoading(); it.destroy() }
        web=null
    }
    override fun onDestroy() {
        oidcDialog?.dismiss();oidcDialog=null
        disposeWeb()
        getSystemService(android.net.ConnectivityManager::class.java).unregisterNetworkCallback(network)
        actions.destroy()
        archive?.password?.fill('\u0000');archive=null
        worker.shutdownNow()
        shelfWorker.shutdown()
        albumWorker.shutdown()
        super.onDestroy()
    }
}
