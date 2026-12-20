package org.wackybooks.app

import android.content.Context
import android.net.Uri
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import org.json.JSONArray
import org.json.JSONObject
import java.io.*
import java.net.URLConnection
import java.security.MessageDigest

class OfflineShelf(private val context: Context, val site: Site, val reader: String) {
    private val directory: File
    init {
        require(reader.matches(Regex("[a-f0-9]{32}")))
        val hash = MessageDigest.getInstance("SHA-256").digest(site.origin.toByteArray()).joinToString("") { "%02x".format(it) }
        directory = File(context.filesDir,"offline/$hash/$reader")
    }
    val scope get()=directory.parentFile!!.name+"/"+reader+"/"
    // Metadata, covers and imports stay private internally. Pin each download to
    // its original volume so changing the destination never moves existing data.
    private val settings=context.getSharedPreferences("offline-volumes",0)
    private val documents by lazy {OfflineDocuments(context,scope)}
    private val volumes get():Map<String,File> {
        val roots=linkedMapOf("internal" to directory)
        if(android.os.Build.VERSION.SDK_INT>=30){
            val storage=context.getSystemService(android.os.storage.StorageManager::class.java)
            for(root in context.getExternalFilesDirs(null).filterNotNull()){
                val volume=storage.getStorageVolume(root) ?:continue
                if(volume.state!=android.os.Environment.MEDIA_MOUNTED)continue
                val key=if(volume.isPrimary)"primary" else volume.uuid ?:continue
                roots[key]=File(root,"offline/$scope")
            }
        }
        return roots
    }
    val destination get()=settings.getString(scope+"default","internal") ?: "internal"
    private fun destinations(local:Map<String,File>,folders:Map<String,OfflineDocuments.Root>)=JSONArray().apply {
        for((key,root) in local){
            val label=when(key){"internal"->"内部存储";"primary"->"共享存储的应用目录";else->"外置存储 · $key"}
            put(JSONObject().put("id",key).put("label",label).put("free",available(root)))
        }
        for((key,root) in folders)put(JSONObject().put("id",key).put("label","所选目录 · "+root.label))
    }
    fun destinations()=destinations(volumes,documents.selected())
    fun selectVolume(id:String){
        require(id in volumes || id in documents.selected())
        check(settings.edit().putString(scope+"default",id).commit())
    }
    fun selectDirectory(uri:Uri){selectVolume(documents.remember(uri))}
    private fun available(dir:File):Long=generateSequence(dir){it.parentFile}.firstOrNull{it.exists()}?.usableSpace ?:0
    private fun locationId(key:String,meta:JSONObject?=savedEntry(key)):String =
        meta?.optString("storageVolume")?.takeIf(String::isNotBlank) ?: settings.getString(scope+key,"internal") ?: "internal"
    private fun downloadVolume(key:String):String =
        if(metadata(key).isFile || settings.contains(scope+key) || File(directory,"$key.partial").exists())locationId(key)
        else destination
    internal fun canDownload(key:String):Boolean {
        val id=downloadVolume(key)
        return id in volumes || id in documents.selected()
    }
    // Directory-provider destinations use an internal checkpoint until verified publication.
    private fun location(key:String,meta:JSONObject?=savedEntry(key)):File {
        val id=locationId(key,meta)
        return if(id.startsWith("directory-"))directory else volumes[id] ?: File(directory,"unavailable")
    }
    fun bytes()=storageUsage(list(includeMissing=true)).getLong("used")
    fun storageUsage(items:JSONArray):JSONObject=synchronized(DownloadService.lock) {
        val byKey=mutableMapOf<String,Long>()
        val local=volumes
        val folders=documents.selected()
        val mounted=destinations(local,folders)
        val externalUsed=mutableMapOf<String,Long>()
        for(i in 0 until items.length()){
            val item=items.getJSONObject(i)
            val key=item.getString("key")
            val id=locationId(key,item)
            val document=item.optString("storageDocument")
            if(document.isNotEmpty()){
                val bytes=folders[id]?.let {documents.bytes(it,document)} ?:0
                byKey[key]=bytes
                externalUsed[id]=(externalUsed[id] ?:0)+bytes
            }
        }
        var total=0L
        for(i in 0 until mounted.length()) {
            val volume=mounted.getJSONObject(i)
            val id=volume.getString("id")
            var used=externalUsed[id] ?:0
            for(entry in local[id]?.listFiles().orEmpty()) {
                val length=if(entry.isFile)entry.length() else entry.walkTopDown().filter {it.isFile}.sumOf {it.length()}
                used+=length
                val key=entry.name.substringBefore('.')
                if(valid(key))byKey[key]=(byKey[key] ?:0L)+length
            }
            volume.put("used",used)
            total+=used
        }
        var identified=0L
        for(i in 0 until items.length()) {
            val item=items.getJSONObject(i)
            val key=item.getString("key")
            val bytes=byKey[key] ?:0L
            item.put("storageBytes",bytes).put("volume",locationId(key,item))
            item.remove("storageDocument");item.remove("storageVolume")
            identified+=bytes
        }
        return JSONObject().put("used",total).put("free",remaining()).put("volumes",mounted)
            .put("otherBytes",(total-identified).coerceAtLeast(0))
    }
    fun remaining()=volumes[destination]?.let(::available) ?:0L
    fun importSpace()=context.filesDir.usableSpace
    internal fun file(key:String):File?=savedEntry(key)?.takeUnless {it.has("storageDocument")}
        ?.let {content(key,it).takeIf(File::isFile)}
    fun subtitle(key:String,index:Int?=null)=if(index==null)File(directory,"$key.vtt") else File(directory,"$key.subs/$index.vtt")
    fun cover(key:String)=File(directory,"$key.cover")
    fun savedEntry(key:String):JSONObject?=if(valid(key))runCatching {readMetadata(key)}.getOrNull() else null
    fun entry(key:String):JSONObject?=savedEntry(key)?.takeIf {storedSize(key,it)!=null}
    private fun mounted(key:String,meta:JSONObject,folders:Map<String,OfflineDocuments.Root>?=null):Boolean =
        locationId(key,meta).let {it in volumes || it in (folders ?: documents.selected())}
    private fun storedSize(key:String,meta:JSONObject,folders:Map<String,OfflineDocuments.Root>?=null):Long? {
        if(!meta.has("storageDocument"))return content(key,meta).takeIf(File::isFile)?.length()
        val root=(folders ?: documents.selected())[locationId(key,meta)] ?:return null
        return documents.bytes(root,meta.getString("storageDocument"))
    }
    private fun storedInput(key:String,meta:JSONObject):FileInputStream {
        if(!meta.has("storageDocument"))return content(key,meta).inputStream()
        val root=documents.selected()[locationId(key,meta)] ?:throw StorageUnavailable()
        return documents.open(root,meta.getString("storageDocument"))
    }
    private fun deleteStored(key:String,meta:JSONObject):Boolean {
        if(!meta.has("storageDocument"))return content(key,meta).delete()
        val root=documents.selected()[locationId(key,meta)] ?:return false
        return documents.remove(root,meta.getString("storageDocument"))
    }
    var encrypted:Boolean
        get()=settings.getBoolean(scope+"encrypted",false)
        set(value){settings.edit().putBoolean(scope+"encrypted",value).apply()}
    fun size(key:String)=requireNotNull(entry(key)).getLong("bytes")
    fun open(key:String,start:Long=0):InputStream = synchronized(DownloadService.lock){
        val meta=requireNotNull(savedEntry(key))
        val stored=storedSize(key,meta) ?:throw IOException("离线文件或存储目录不可用")
        val input=storedInput(key,meta)
        if(meta.has("vault"))OfflineVault.stream(input,stored,scope+key+meta.getString("vault"),meta.getLong("bytes"),start)
        else try {input.apply {channel.position(start)}} catch(e:Exception){input.close();throw e}
    }
    internal fun importPart(key:String)=DownloadPart(
        File(directory,if(encrypted)"$key.partial.vault" else "$key.partial"),
        if(encrypted)"import:$scope$key" else null
    )
    internal fun partial(key:String)=File(location(key),"$key.partial")
    fun discardPartial(key:String) {
        if(!valid(key))return
        for(dir in setOf(directory,location(key))){File(dir,"$key.partial").delete();File(dir,"$key.partial.vault").delete();File(dir,"$key.sealed").delete()}
        if(!metadata(key).exists())settings.edit().remove(scope+key).apply()
        for(ext in listOf("version","arttmp","subtmp","checkpoint","parts","sealed","etag")) File(directory,"$key.$ext").delete()
        File(directory,"$key.extra").deleteRecursively()
        File(directory,"$key.subparts").deleteRecursively()
        File(directory,"$key.imageparts").deleteRecursively()
        if(!metadata(key).isFile)File(directory,"$key.images").deleteRecursively()
    }
    private fun valid(key:String) = key.matches(Regex("(track|book|local)-[0-9]+"))
    private fun metadata(key:String) = File(directory,"$key.json")
    private fun content(key:String,meta:JSONObject?=savedEntry(key)):File {
        val alt=meta?.optBoolean("alternate")==true
        return File(location(key,meta),if(alt)"$key.alt" else "$key.data")
    }
    private fun digest(input:InputStream,progress:()->Unit={}):String {
        val hash=MessageDigest.getInstance("SHA-256")
        val buffer=ByteArray(256*1024)
        input.use {
            var blocks=0
            while(true){
                val count=it.read(buffer)
                if(count<0)break
                hash.update(buffer,0,count)
                if(++blocks%16==0)progress()
            }
        }
        return hash.digest().joinToString(""){"%02x".format(it)}
    }
    private fun attachments(key:String,meta:JSONObject,staged:Boolean):Map<String,File> = buildMap {
        if(meta.optBoolean("cover")) put("cover",if(staged)File(directory,"$key.arttmp") else cover(key))
        if(meta.optBoolean("subtitle")) put("subtitle",if(staged)File(directory,"$key.subtmp") else subtitle(key))
        val tracks=meta.optJSONArray("subtitles") ?:JSONArray()
        for(i in 0 until tracks.length()){
            val index=tracks.getJSONObject(i).getInt("index")
            put("sub-$index",if(staged)File(directory,"$key.subparts/$index.vtt") else subtitle(key,index))
        }
        val images=File(directory,if(staged)"$key.imageparts" else "$key.images")
        for(image in images.listFiles().orEmpty()){
            if(image.name.matches(Regex("[0-9]+")))put("image-${image.name}",image)
        }
        meta.optJSONObject("attachmentHashes")?.keys()?.forEach { name ->
            if(name.matches(Regex("image-[0-9]+"))) putIfAbsent(name,File(images,name.substringAfter('-')))
        }
    }
    private fun sealedAttachments(key:String,meta:JSONObject):File? =
        meta.optString("attachmentVault").takeIf {it.matches(Regex("[a-f0-9-]{36}"))}
            ?.let {File(directory,"$key.attach-$it")}

    private fun plainAttachment(key:String,name:String):File? = when {
        name=="cover" -> cover(key)
        name=="subtitle" -> subtitle(key)
        name.matches(Regex("sub-[0-9]+")) -> subtitle(key,name.substringAfter('-').toInt())
        name.matches(Regex("image-[0-9]+")) -> File(directory,"$key.images/"+name.substringAfter('-'))
        else -> null
    }
    private fun attachmentFile(key:String,name:String,meta:JSONObject):File? {
        val plain=plainAttachment(key,name) ?:return null
        val vault=sealedAttachments(key,meta) ?:return plain
        if(!meta.getJSONObject("attachmentSizes").has(name))return null
        return File(vault,name)
    }
    private fun attachmentInput(key:String,name:String,file:File,meta:JSONObject):InputStream {
        val id=meta.optString("attachmentVault")
        return if(id.isBlank())file.inputStream() else
            OfflineVault.stream(file,"${scope}$key/$id/$name",meta.getJSONObject("attachmentSizes").getLong(name),0)
    }
    fun hasAttachment(key:String,name:String):Boolean=synchronized(DownloadService.lock) {
        val meta=entry(key) ?:return false
        attachmentFile(key,name,meta)?.isFile==true
    }
    fun openAttachment(key:String,name:String,maxBytes:Long=Long.MAX_VALUE):InputStream?=synchronized(DownloadService.lock) {
        val meta=entry(key) ?:return null
        val file=attachmentFile(key,name,meta)?.takeIf {it.isFile} ?:return null
        val size=meta.optJSONObject("attachmentSizes")?.optLong(name,-1) ?:file.length()
        if(size !in 1..maxBytes)return null
        attachmentInput(key,name,file,meta)
    }
    private fun prepareAttachments(key:String,meta:JSONObject,parts:Map<String,DownloadPart>,checkpoint:()->Unit):File {
        val id=java.util.UUID.randomUUID().toString()
        val dest=File(directory,"$key.attach-$id")
        check(directory.usableSpace>parts.values.sumOf {it.length()}+32L*1024*1024)
        check(dest.mkdir())
        try {
            val sizes=JSONObject()
            val hashes=meta.optJSONObject("attachmentHashes") ?:JSONObject()
            for((name,file) in parts) {
                checkpoint()
                val actual=digest(file.input(),checkpoint)
                check(!hashes.has(name) || hashes.getString(name)==actual)
                hashes.put(name,actual);sizes.put(name,file.length())
                OfflineVault.seal(file.input(),file.length(),File(dest,name),"${scope}$key/$id/$name",checkpoint)
            }
            meta.put("attachmentVault",id).put("attachmentSizes",sizes).put("attachmentHashes",hashes)
            return dest
        } catch(e:Exception){dest.deleteRecursively();throw e}
    }
    private fun clearPlainAttachments(key:String) {
        cover(key).delete();subtitle(key).delete()
        File(directory,"$key.images").deleteRecursively();File(directory,"$key.subs").deleteRecursively()
    }
    private fun pruneAttachmentVaults(key:String,keep:File?) {
        directory.listFiles().orEmpty().filter {it!=keep && it.name.startsWith("$key.attach-")}.forEach {it.deleteRecursively()}
    }
    fun verify(key:String,active:()->Boolean={true}):String {
        val meta=savedEntry(key) ?:return "missing"
        if(!mounted(key,meta))return "unavailable"
        val stored=storedSize(key,meta) ?:return "missing"
        check(active())
        val hashes=meta.optJSONObject("attachmentHashes")
        val attached=if(meta.has("attachmentVault")) {
            val vault=requireNotNull(sealedAttachments(key,meta))
            meta.getJSONObject("attachmentSizes").keys().asSequence().associateWith {File(vault,it)}
        } else attachments(key,meta,false)
        if(!meta.has("vault") && stored!=meta.getLong("bytes"))return "damaged"
        if(attached.values.any { !it.isFile || it.length()==0L })return "damaged"
        fun checkpoint(){check(active())}
        val actual=try {
            if(meta.has("sha256") || meta.has("vault"))digest(open(key),::checkpoint) else null
        } catch(e:IOException) {
            return if(e.cause is javax.crypto.AEADBadTagException)"damaged" else throw e
        } catch(_:IllegalArgumentException){return "damaged"}
        if(meta.has("sha256") && actual!=meta.getString("sha256"))return "damaged"
        if(hashes!=null){
            for((name,asset) in attached){
                checkpoint()
                val hash=try {digest(attachmentInput(key,name,asset,meta),::checkpoint)}
                catch(e:IOException){if(e.cause is javax.crypto.AEADBadTagException)return "damaged" else throw e}
                catch(_:IllegalArgumentException){return "damaged"}
                if(hashes.optString(name)!=hash)return "damaged"
            }
        }
        checkpoint()
        return if(actual==null || hashes==null && (attached.isNotEmpty() || meta.optString("format")=="chm"))"legacy" else "ok"
    }
    // Relocate the stored bytes, including any ciphertext, without changing
    // account, version, metadata or attachments. The old slot remains readable
    // until the new file has been written, checked and selected.
    fun relocate(key:String,target:String,saved:Long,active:()->Boolean):String {
        if(!valid(key) || key.startsWith("local-"))return "unsupported"
        val original=savedEntry(key) ?:return "missing"
        val folders=documents.selected()
        val destRoot=volumes[target]
        val folder=folders[target]
        if(destRoot==null && folder==null || !mounted(key,original,folders))return "unavailable"
        val oldVolume=locationId(key,original)
        if(oldVolume==target)return "same"
        val bytes=storedSize(key,original,folders) ?:return "missing"
        if(original.optLong("saved")!=saved || !active())return "busy"
        fun checkpoint(){check(active() && !Thread.currentThread().isInterrupted)}
        val expected=digest(storedInput(key,original),::checkpoint)
        var document:String?=null
        var published=false
        val staged=destRoot?.let {root->
            check(root.isDirectory || root.mkdirs())
            if(root.usableSpace<bytes+32L*1024*1024)return "space"
            root.listFiles().orEmpty().filter {it.name.startsWith("$key.move-")}.forEach {it.delete()}
            File.createTempFile("$key.move-",".part",root)
        }
        try {
            if(folder!=null){
                document=storedInput(key,original).use {documents.store(folder,it,::checkpoint)}
                verifyDocument(folder,document,bytes,expected,::checkpoint)
            } else {
                requireNotNull(staged).outputStream().use {out->storedInput(key,original).use {input->
                    val buffer=ByteArray(256*1024)
                    while(true){
                        checkpoint()
                        val n=input.read(buffer)
                        if(n<0)break
                        out.write(buffer,0,n)
                    }
                    out.fd.sync()
                }}
                check(staged.length()==bytes && digest(staged.inputStream(),::checkpoint)==expected)
            }
            synchronized(DownloadService.lock) {
                checkpoint()
                val latest=requireNotNull(savedEntry(key))
                check(sameCopy(key,original,latest) && latest.optLong("saved")==saved && storedSize(key,latest)==bytes)
                latest.put("storageVolume",target)
                val moved=staged?.let {tmp->File(destRoot,content(key,original).name).also {check(tmp.renameTo(it))}}
                if(document==null)latest.remove("storageDocument") else latest.put("storageDocument",document)
                try {writeMetadata(key,latest)}catch(e:Exception){moved?.delete();throw e}
                published=true
                return if(deleteStored(key,original))"moved" else "duplicate"
            }
        } finally {
            staged?.delete()
            if(!published && folder!=null && document!=null)documents.remove(folder,document)
        }
    }
    private fun sameCopy(key:String,a:JSONObject,b:JSONObject)=locationId(key,a)==locationId(key,b) &&
        a.optString("storageDocument")==b.optString("storageDocument") &&
        a.optLong("saved")==b.optLong("saved") && a.optBoolean("alternate")==b.optBoolean("alternate")
    private fun verifyDocument(root:OfflineDocuments.Root,id:String,size:Long,sha:String,checkpoint:()->Unit){
        check(documents.bytes(root,id)==size)
        check(digest(documents.open(root,id).apply {
            try {channel.position(0)}catch(e:Exception){close();throw e}
        },checkpoint)==sha)
    }
    private data class DocumentStage(val root:OfflineDocuments.Root,val id:String)
    private fun stageDocument(volume:String,prepared:File,checkpoint:()->Unit):DocumentStage? {
        if(!volume.startsWith("directory-"))return null
        val root=documents.selected()[volume] ?:throw StorageUnavailable()
        val sha=digest(prepared.inputStream(),checkpoint)
        val id=documents.store(root,prepared,checkpoint)
        try {verifyDocument(root,id,prepared.length(),sha,checkpoint)}
        catch(e:Exception){documents.remove(root,id);throw e}
        return DocumentStage(root,id)
    }
    // Keep the active file and its metadata intact until the replacement is complete.
    fun encryptExisting(key:String,active:()->Boolean) {
        val meta=requireNotNull(entry(key))
        if(meta.has("vault") && meta.has("attachmentVault")){
            synchronized(DownloadService.lock){
                check(active())
                val latest=requireNotNull(entry(key))
                check(latest.has("vault") && latest.has("attachmentVault"))
                if(!isSealed(metadata(key)))writeMetadata(key,latest)
            }
            return
        }
        val stored=requireNotNull(storedSize(key,meta))
        check(active())
        val wasSealed=meta.has("vault")
        val prepared=if(wasSealed)null else {
            check(stored==meta.getLong("bytes"))
            prepareContent(key,stored,{storedInput(key,meta)},meta){check(active())}
        }
        var remote:DocumentStage?=null
        var attachmentPack:File?=null
        var published=false
        try {
            if(prepared!=null)remote=stageDocument(locationId(key,meta),prepared){check(active())}
            attachmentPack=prepareAttachments(key,meta,attachments(key,meta,false).mapValues {DownloadPart(it.value)}){check(active())}
            synchronized(DownloadService.lock){
                check(active())
                val latest=requireNotNull(entry(key))
                check(sameCopy(key,meta,latest) && latest.has("vault")==wasSealed && !latest.has("attachmentVault"))
                for(field in listOf("sha256","vault","attachmentVault","attachmentSizes","attachmentHashes"))
                    latest.put(field,meta.opt(field))
                if(prepared==null)writeMetadata(key,latest) else publish(key,prepared,latest,locationId(key,latest),remote)
                published=true
                clearPlainAttachments(key)
                pruneAttachmentVaults(key,attachmentPack)
            }
        } finally {
            prepared?.delete()
            if(!published){
                attachmentPack?.deleteRecursively()
                remote?.let {documents.remove(it.root,it.id)}
            }
        }
    }
    private fun prepare(key:String,tmp:DownloadPart,meta:JSONObject,seal:Boolean,progress:()->Unit={}):File {
        if(seal)return prepareContent(key,tmp.length(),tmp::input,meta,progress)
        val actual=digest(tmp.input(),progress)
        check(!meta.has("sha256") || meta.getString("sha256")==actual)
        meta.put("bytes",tmp.length()).put("sha256",actual)
        return tmp.file
    }
    private fun prepareContent(key:String,size:Long,source:()->InputStream,meta:JSONObject,progress:()->Unit):File {
        val actual=digest(source(),progress)
        check(!meta.has("sha256") || meta.getString("sha256")==actual)
        meta.put("bytes",size).put("sha256",actual)
        val volume=location(key);require(volume.usableSpace>size+32L*1024*1024)
        val sealed=File(volume,"$key.sealed")
        val id=java.util.UUID.randomUUID().toString();meta.put("vault",id)
        try { OfflineVault.seal(source(),size,sealed,scope+key+id,progress);return sealed }
        catch(e:Exception){sealed.delete();throw e}
    }
    // Switch metadata only after the complete replacement is durable. A failed write leaves the old slot readable.
    private fun publish(key:String,prepared:File,meta:JSONObject,volume:String=locationId(key),remote:DocumentStage?=null) {
        val previous=savedEntry(key)
        if(remote!=null){
            if(documents.selected()[volume]?.tree!=remote.root.tree)throw StorageUnavailable()
            writeMetadata(key,meta.put("storageVolume",volume).put("storageDocument",remote.id).put("alternate",false))
            previous?.let {deleteStored(key,it)}
            return
        }
        val root=volumes[volume] ?:throw StorageUnavailable()
        val old=previous?.let {content(key,it)}
        val alternate=previous?.has("storageDocument")!=true && old?.isFile==true && old.extension=="data"
        val dest=File(root,if(alternate)"$key.alt" else "$key.data")
        check(prepared.renameTo(dest))
        meta.remove("storageDocument")
        try {writeMetadata(key,meta.put("alternate",alternate).put("storageVolume",volume))}
        catch(e:Exception){dest.delete();throw e}
        if(old!=dest)previous?.let {deleteStored(key,it)}
    }
    fun list(includeMissing:Boolean=false):JSONArray {
        val result=JSONArray()
        val folders=documents.selected()
        directory.listFiles()?.filter { it.extension=="json" && valid(it.nameWithoutExtension) }?.forEach {
            runCatching {
                val key=it.nameWithoutExtension
                val data=readMetadata(key)
                val present=storedSize(key,data,folders)!=null
                if(present || includeMissing)result.put(data.apply{
                    if(has("vault") && isSealed(it))put("sealedMetadata",true)
                    if(!present)put("integrity",if(mounted(key,data,folders))"missing" else "unavailable")
                })
            }
        }
        return result
    }
    fun clear(keepLocal:Boolean=false) = synchronized(DownloadService.lock) {
        val records=list(includeMissing=true)
        for(i in 0 until records.length()){
            val record=records.getJSONObject(i)
            if(record.has("storageDocument"))deleteStored(record.getString("key"),record)
        }
        documents.clear()
        for(dir in volumes.values)if(dir!=directory)dir.deleteRecursively()
        val edit=settings.edit();settings.all.keys.filter{it.startsWith(scope)}.forEach{edit.remove(it)};edit.apply()
        if (!keepLocal) directory.deleteRecursively()
        else directory.listFiles()?.filterNot { it.name.startsWith("local-") }?.forEach { it.deleteRecursively() }
    }
    fun remove(key:String):Unit=synchronized(DownloadService.lock) {
        if (!valid(key)) return
        savedEntry(key)?.takeIf {it.has("storageDocument")}?.let {deleteStored(key,it)}
        metadata(key).delete()
        for(root in volumes.values) {
            File(root,"$key.data").delete();File(root,"$key.alt").delete()
            root.listFiles().orEmpty().filter {it.name.startsWith("$key.move-")}.forEach {it.delete()}
        }
        clearPlainAttachments(key)
        pruneAttachmentVaults(key,null)
        discardPartial(key)
        File(directory,"$key.version").delete()
    }
    fun update(key:String,record:JSONObject):Unit=synchronized(DownloadService.lock) {
        if (!valid(key) || !metadata(key).exists()) return
        val meta=readMetadata(key)
        if (meta.getJSONObject("record").getString("ContentVersion")!=record.getString("ContentVersion")) {
            // An available new version is not a revocation. Keep the offline copy until replacement succeeds.
            if(!meta.optBoolean("outdated"))writeMetadata(key,meta.put("outdated",true))
            return
        }
        meta.remove("outdated")
        if (record.getLong("Revision") >= meta.getJSONObject("record").getLong("Revision"))
            writeMetadata(key,meta.put("record",record))
    }
    private fun isSealed(file:File)=file.inputStream().use {it.read()==0}
    private fun readJSON(file:File,binding:String):JSONObject {
        val bytes=file.readBytes()
        val data=if(bytes.firstOrNull()==0.toByte()) {
            OfflineVault.decrypt(binding,bytes.copyOfRange(1,bytes.size))
        } else bytes
        return JSONObject(data.toString(Charsets.UTF_8))
    }
    private fun readMetadata(key:String)=readJSON(metadata(key),"metadata:$scope$key")
    private fun writeJSON(file:File,meta:JSONObject,binding:String?) {
        val tmp=File.createTempFile("meta",".part",directory)
        try {
            val bytes=meta.toString().toByteArray(Charsets.UTF_8)
            tmp.outputStream().use { out ->
                if(binding==null)out.write(bytes) else {
                    out.write(0);out.write(OfflineVault.encrypt(binding,bytes))
                }
                out.fd.sync()
            }
            check(tmp.renameTo(file))
        } finally { tmp.delete() }
    }
    private fun writeMetadata(key:String,meta:JSONObject)=writeJSON(
        metadata(key),meta,if(meta.has("vault") || encrypted || metadata(key).isFile && isSealed(metadata(key)))
            "metadata:$scope$key" else null
    )
    // Imported documents have no server id. Their positions stay on this device.
    fun importDocument(uri:android.net.Uri,title:String,format:String) {
        require(uri.scheme=="content" && LocalFormats.limit(format)>0)
        var id=System.currentTimeMillis()
        while(metadata("local-$id").exists() || importPart("local-$id").file.exists())id++
        val key="local-$id"
        directory.mkdirs()
        val tmp=importPart(key)
        try {
            val limit=minOf(importSpace()-(32L shl 20),LocalFormats.limit(format))
            requireNotNull(context.contentResolver.openInputStream(uri)).use {input->
                tmp.output(false).use {out->
                    val buf=ByteArray(65536);var size=0L
                    while(true){val n=input.read(buf);if(n<0)break;size+=n;require(size<=limit);out.write(buf,0,n)}
                    require(size>0)
                }
            }
            tmp.sync()
            val prefs=context.getSharedPreferences("sites",0)
            synchronized(DownloadService.lock) {
                check(prefs.getString("reader",null)==reader && prefs.getString("origin",null)==site.origin)
                finishImport(id,title,format,tmp)
            }
        } finally {tmp.delete()}
    }
    internal fun finishImport(id:Long,title:String,format:String,tmp:DownloadPart=importPart("local-$id")){
        val key="local-$id"
        check(!content(key).exists() && !metadata(key).exists())
        val record=JSONObject().put("Position",0).put("Revision",0).put("ContentVersion",key)
        val data=JSONObject().put("id",id).put("kind","local").put("format",format).put("title",title).put("key",key)
            .put("image",LocalFormats.image(format)).put("media",LocalFormats.media(format)).put("audio",LocalFormats.audio(format))
            .put("reader",reader).put("record",record).put("saved",id).put("bytes",tmp.length())
        val prepared=prepare(key,tmp,data,encrypted || tmp.sealed)
        try {
            if(data.has("vault"))prepareAttachments(key,data,emptyMap()){}
            publish(key,prepared,data)
        } catch(e:Exception) {
            sealedAttachments(key,data)?.deleteRecursively()
            throw e
        } finally {prepared.delete();tmp.delete()}
    }
    // Match bytes, never just a title. Preserve the imported original as a separate copy.
    fun associate(key:String,id:Long):JSONObject {
        require(key.startsWith("local-") && id>0)
        val local=requireNotNull(entry(key));val length=size(key)
        val cookie=requireNotNull(site.cookie())
        require(site.json("/api/session",cookie=cookie).optString("readerKey")==reader)
        val record=site.json("/api/progress?kind=book&id=$id",cookie=cookie)
        val c=site.connect("/api/book/$id/download",cookie)
        try {
            c.setRequestProperty("Accept-Encoding","identity")
            require(c.responseCode==200 && c.contentLengthLong==length)
            c.inputStream.buffered().use { remote->open(key).buffered().use { localStream->
                val a=ByteArray(65536);val b=ByteArray(65536)
                while(true){val n=remote.read(a);if(n<0)break;java.io.DataInputStream(localStream).readFully(b,0,n)
                    for(i in 0 until n)require(a[i]==b[i])}
                require(localStream.read()==-1)
            }}
        } finally {c.disconnect()}
        val target="book-$id"
        val request=JSONObject().put("kind","book").put("id",id).put("title",local.getString("title")).put("format",local.getString("format"))
        if(entry(target)?.optJSONObject("record")?.optString("ContentVersion")!=record.getString("ContentVersion"))download(request){_,_->}
        update(target,record)
        val result=requireNotNull(entry(target))
        require(result.getJSONObject("record").getString("ContentVersion")==record.getString("ContentVersion"))
        return result
    }
    // Older shelf entries lack the original request. Retain the output format for compatible copies.
    fun request(meta:JSONObject):JSONObject? {
        if(meta.optString("kind")=="local")return null
        return meta.optJSONObject("source")?.apply {remove("automatic")} ?: JSONObject().apply {
            for(field in listOf("id","kind","title","artist","album","image","order","format")) put(field,meta.opt(field))
            val video=meta.optBoolean("media") && meta.optString("kind")=="book"
            put("video",video)
            put("convert",video || meta.optString("kind")=="track" && meta.optString("format")=="mp3")
        }
    }
    fun compatibleVideoRequest(key:String):JSONObject? {
        if(!key.matches(Regex("book-[0-9]+")))return null
        val meta=savedEntry(key) ?: return null
        if(meta.optString("kind")!="book" || !meta.optBoolean("media"))return null
        return request(meta)?.put("video",true)?.put("convert",true)
    }

    fun download(d:JSONObject,progress:(Long,Long)->Unit) {
        try {downloadItem(d,progress)}
        catch(e:IOException){
            if(e.cause is javax.crypto.AEADBadTagException){
                discardPartial("${d.getString("kind")}-${d.getLong("id")}")
            }
            throw e
        }
    }
    private fun downloadItem(d:JSONObject,progress:(Long,Long)->Unit) {
        val kind=d.getString("kind")
        val id=d.getLong("id")
        val key="$kind-$id"
        require(valid(key) && kind in listOf("book","track"))
        val cookie=requireNotNull(site.cookie())
        val session=site.json("/api/session",cookie=cookie)
        check(reader==session.optString("readerKey"))
        val record=site.json("/api/progress?kind=$kind&id=$id",cookie=cookie)
        val choices=runCatching {site.json("/api/offline/item?kind=$kind&id=$id",cookie=cookie)}.getOrNull()
        val format=d.getString("format")
        val video=d.optBoolean("video") || format in listOf("mp4","webm")
        val convert=d.optBoolean("convert") || d.optBoolean("cue")
        val comic=kind=="book" && format in setOf("cbr","cb7","cbt")
        val legacyOffice=kind=="book" && format in setOf("doc","xls","ppt","rtf")
        val office=kind=="book" && session.optBoolean("offlineOffice") && (legacyOffice || format in setOf("docx","xlsx","pptx","odt","ods","odp"))
        if(legacyOffice && !office)throw IOException("服务端未启用 Office 排版转换")
        val output=when { office -> "pdf"; convert && kind=="track" -> "mp3"; convert && video -> "mp4"; else -> format }
        val path=when {
            kind=="track" -> "/api/audio/file?id=$id" + if(convert) "&compat=mp3&start=0" else ""
            video -> "/api/book/$id/file" + if(convert) buildString {
                append("?compat=1&start=0")
                for(field in listOf("tone","audio","bitmap","delay")){
                    val value=d.optString(field)
                    if(value.isNotBlank())append("&$field="+android.net.Uri.encode(value))
                }
            } else ""
            format=="chm" -> "/api/book/$id/manifest"
            comic -> "/api/book/$id/file?comic=cbz"
            office -> "/api/book/$id/file?office=pdf"
            else -> "/api/book/$id/file?preview=1&page=0"
        }
        directory.mkdirs()
        val volumeId=synchronized(DownloadService.lock){
            val chosen=downloadVolume(key)
            if(!canDownload(key))throw StorageUnavailable()
            check(settings.edit().putString(scope+key,chosen).commit());chosen
        }
        val volume=location(key)
        check(volume.isDirectory || volume.mkdirs())
        val seal=encrypted || savedEntry(key)?.has("vault")==true
        val plain=File(volume,"$key.partial")
        val secured=File(directory,"$key.partial.vault")
        val stamp=File(directory,"$key.version")
        val version=record.getString("ContentVersion")+path
        val storedVersion=(if(seal)"sealed:" else "")+version
        val same=stamp.isFile && stamp.readText()==storedVersion
        val extras=File(directory,"$key.extra")
        val checkpoint=File(directory,"$key.parts")
        val validator=File(directory,"$key.etag")
        if(!same) {
            plain.delete();secured.delete();checkpoint.delete();validator.delete()
            extras.deleteRecursively()
            for(ext in listOf("arttmp","subtmp","subparts","imageparts"))
                File(directory,"$key.$ext").deleteRecursively()
        }
        if(volume!=directory)File(directory,"$key.partial").delete()
        if(seal)plain.delete() else secured.delete()
        extras.mkdirs()
        val stageBinding="download:$scope$key:$version"
        val pendingFile=if(seal)secured else plain
        val tmp=try {DownloadPart(pendingFile,stageBinding.takeIf {seal})}
        catch(_:IllegalArgumentException){
            pendingFile.delete();checkpoint.delete();validator.delete()
            DownloadPart(pendingFile,stageBinding.takeIf {seal})
        }
        val saved=if(same && tmp.file.exists())runCatching {
            readJSON(checkpoint,"$stageBinding:checkpoint").also { data ->
                val points=data.getJSONArray("offsets")
                require(points.length()>1 && points.getLong(points.length()-1) in 1..tmp.length())
            }
        }.getOrNull() else null
        val legacyRange=!convert && format !in listOf("chm","txt","md","csv","mid","midi","tif","tiff","heic","heif","avif","svg")
        val resume=same && (saved!=null || validator.isFile || legacyRange)
        if(!resume) {checkpoint.delete();tmp.delete();validator.delete()}
        stamp.writeText(storedVersion)
        val meta=JSONObject().put("id",id).put("key",key).put("format",output).put("kind",kind)
            .put("favorite",choices?.optBoolean("favorite") ?: d.optBoolean("favorite")).put("tags",choices?.optJSONArray("tags") ?: d.optJSONArray("tags") ?: JSONArray())
            .put("lists",choices?.optJSONObject("lists"))
            .put("marks",choices?.optJSONArray("marks") ?: JSONArray())
            .put("source",JSONObject(d.toString()).apply { for(k in listOf("state","error","attempt","after","speed","done","size","created"))remove(k) })
            .put("reader",reader).put("title",d.getString("title")).put("record",record)
            .put("media",kind=="track" || video).put("image",d.optBoolean("image"))
            .put("artist",d.optString("artist")).put("album",d.optString("album"))
            .put("order",d.optInt("order")).put("saved",System.currentTimeMillis())
        if(video && convert)d.optString("tone").takeIf{it in setOf("PQ","HLG")}?.let{meta.put("sdrFrom",it)}
        val offsets=saved?.getJSONArray("offsets") ?: JSONArray().put(0)
        if(saved!=null){
            tmp.truncate(offsets.getLong(offsets.length()-1))
            meta.put("encoding",saved.optString("encoding"))
            if(comic)meta.put("format",saved.optString("format",format))
        }else checkpoint.delete()
        fun checkpoint(pages:Int,complete:Boolean=false){
            val count=offsets.length()-1
            val total=meta.optJSONArray("titles")?.length() ?: pages
            if(!complete && count>16 && count!=total && count%minOf(128,1+count/16)!=0)return
            tmp.sync()
            val data=JSONObject().put("pages",pages).put("format",meta.getString("format")).put("offsets",offsets).put("encoding",meta.optString("encoding")).put("titles",meta.optJSONArray("titles")).put("outline",meta.optJSONArray("outline"))
            writeJSON(checkpoint,data,"$stageBinding:checkpoint".takeIf {seal})
        }
        fun transfer(url:String,append:Boolean,part:Int):Int {
            val (c,start)=requestBytes(url,cookie,tmp,validator,append && part==0,legacyRange && part==0) {
                progress(tmp.length(),-1)
            }
            try {
                if(c.responseCode!=200 && c.responseCode!=206) throw ResponseError(c.responseCode)
                if(comic && part==0){
                    if(c.contentType?.substringBefore(';')=="application/vnd.comicbook+zip") meta.put("format","cbz")
                    else if(format!="cbt")throw IOException("服务端不支持离线漫画转换，请升级服务端")
                }
                if(office && c.contentType?.substringBefore(';')!="application/pdf")throw IOException("服务端未返回 Office 排版 PDF")
                val keep=c.responseCode==206 || part>0
                val length=c.contentLengthLong
                val offset=if(part>0) tmp.length() else start
                val size=if(length<0) -1L else length+if(keep)offset else 0L
                require(length<0 || length<tmp.file.parentFile!!.usableSpace-32*1024*1024)
                val count=c.getHeaderFieldInt("X-Text-Pages",1)
                require(count in 1..100000)
                c.getHeaderField("X-Text-Encoding")?.let { meta.put("encoding",it) }
                c.inputStream.use { input -> tmp.output(keep).use { out ->
                    if(part==0) saveValidator(validator,c)
                    val buf=ByteArray(65536);var done=if(keep)offset else 0L
                    while(true) {
                        val n=input.read(buf);if(n<0) break
                        if(done/1048576!=(done+n)/1048576) check(tmp.file.parentFile!!.usableSpace>32*1024*1024)
                        out.write(buf,0,n);done+=n
                        progress(done,if(count>1 || format=="chm") -1 else size)
                    }
                    if(size>=0 && done!=size) throw EOFException()

                } }
                if(count==1 && format!="chm")tmp.sync()
                offsets.put(tmp.length())
                return count
            } finally { c.disconnect() }
        }
        val manifest=if(format=="chm") path+(if('?' in path)"&" else "?")+"outline=1" else path
        val pages=saved?.getInt("pages") ?: transfer(manifest,resume,0)
        if(format=="chm") {
            val pack=if(saved==null)org.json.JSONTokener(tmp.input().bufferedReader().use {it.readText()}).nextValue() else saved
            val titles=if(pack is JSONObject) pack.getJSONArray("titles") else pack as JSONArray
            require(titles.length() in 1..5000)
            meta.put("titles",titles).put("outline",(pack as? JSONObject)?.optJSONArray("outline"))
            if(saved==null){tmp.delete();offsets.remove(1)}
            for(i in (offsets.length()-1) until titles.length()) {transfer("/api/book/$id/chapter?index=$i",i>0,i+1);checkpoint(pages)}
            meta.put("offsets",offsets)
        } else if(pages>1) {
            checkpoint(pages)
            for(i in (offsets.length()-1) until pages) {transfer(path.substringBeforeLast('=')+"=$i",true,i);checkpoint(pages)}
            meta.put("offsets",offsets)
        }
        // Persist a finished stream or preview before requesting any attachments.
        checkpoint(pages,true)
        val stagedAttachments=linkedMapOf<String,DownloadPart>()
        fun extra(name:String,url:String,dest:File,max:Long):Boolean {
            val cached=File(extras,MessageDigest.getInstance("SHA-256").digest(url.toByteArray()).joinToString(""){"%02x".format(it)})
            val binding="$stageBinding:attachment:${cached.name}".takeIf {seal}
            fun useCached():Boolean {
                if(seal){
                    val part=runCatching {DownloadPart(cached,binding)}.getOrElse {cached.delete();return false}
                    if(part.length()==0L){cached.delete();return false}
                    stagedAttachments[name]=part
                } else cached.copyTo(dest,overwrite=true)
                return true
            }
            if(cached.isFile && useCached())return true
            val partialFile=File(extras,cached.name+".partial")
            val tag=File(extras,cached.name+".etag")
            val part=try {DownloadPart(partialFile,binding)}
            catch(_:IllegalArgumentException){
                partialFile.delete();tag.delete();DownloadPart(partialFile,binding)
            }
            val (c,start)=requestBytes(url,cookie,part,tag,true,false){progress(tmp.length(),-1)}
            try {
                if(c.responseCode in listOf(204,404,422)) {part.delete();tag.delete();return false}
                if(c.responseCode!=200 && c.responseCode!=206) throw ResponseError(c.responseCode)
                require(start<=max && c.contentLengthLong in -1..(max-start))
                c.inputStream.use { input -> part.output(start>0).use { out ->
                    saveValidator(tag,c)
                    val bytes=ByteArray(32768);var total=start
                    while(true) {
                        val n=input.read(bytes);if(n<0)break
                        total+=n
                        require(total<=max && extras.usableSpace>32L*1024*1024)
                        out.write(bytes,0,n)
                        progress(tmp.length(),-1)
                    }
                    if(c.contentLengthLong>=0 && total-start!=c.contentLengthLong)throw EOFException()
                    if(total==0L)return false
                } }
                part.sync()
                check(part.file.renameTo(cached));tag.delete()
                return useCached()
            } finally { c.disconnect() }
        }

        if(format=="chm") {
            val images=File(directory,"$key.imageparts").apply {deleteRecursively();mkdirs()}
            val refs=mutableSetOf<String>()
            val pattern=Regex("/api/book/$id/resource[?]index=([0-9]+)")
            DataInputStream(tmp.input()).use {input->
                for(i in 0 until offsets.length()-1) {
                    val size=offsets.getLong(i+1)-offsets.getLong(i);require(size in 0..(32L shl 20))
                    val data=ByteArray(size.toInt());input.readFully(data)
                    pattern.findAll(data.toString(Charsets.UTF_8)).forEach {refs.add(it.groupValues[1])}
                }
            }
            for(index in refs) {
                progress(tmp.length(),-1)
                check(directory.usableSpace>64L*1024*1024)
                val dest=File(images,index)
                if(!extra("image-$index","/api/book/$id/resource?index=$index",dest,32L shl 20)) dest.delete()
            }
        }
        val coverURL=if(kind=="track") "/api/audio/cover?id=$id" else "/api/book/$id/cover"
        val coverPart=File(directory,"$key.arttmp")
        val art=extra("cover",coverURL,coverPart,8L shl 20)
        val sub=d.optString("subtitle")
        val subPart=File(directory,"$key.subtmp")
        val shift=(d.optDouble("delay",0.0)*1000).toLong().coerceIn(-60000,60000)
        val subtitle=video && sub.isNotBlank() && extra("subtitle","/api/book/$id/subtitle?track="+android.net.Uri.encode(sub)+"&shiftMs=$shift",subPart,16L shl 20)
        check(!video || sub.isBlank() || subtitle)
        val tracks=JSONArray();val tempSubs=File(directory,"$key.subparts");tempSubs.deleteRecursively()
        val choicesSub=d.optJSONArray("subtitles")
        if(subtitle && choicesSub!=null){
            val selected=(0 until choicesSub.length()).firstNotNullOfOrNull {i->
                choicesSub.optJSONObject(i)?.takeIf{it.optString("id")==sub}?.optString("label")?.takeIf(String::isNotBlank)
            }
            if(selected!=null)meta.put("subtitleLabel",selected)
        }
        if(subtitle)meta.put("subtitleOffsetMs",shift)
        if(video && choicesSub!=null){
            tempSubs.mkdirs()
            for(i in 0 until minOf(12,choicesSub.length())) {
                val track=choicesSub.optJSONObject(i) ?:continue
                val ident=track.optString("id")
                if(ident.isBlank() || (ident==sub && subtitle))continue
                val dest=File(tempSubs,"$i.vtt")
                progress(tmp.length(),-1)
                if(extra("sub-$i","/api/book/$id/subtitle?track="+android.net.Uri.encode(ident),dest,8L shl 20)){
                    tracks.put(JSONObject().put("index",i).put("label",track.optString("label").ifBlank {"字幕 "+(i+1)}))
                }else dest.delete()
            }
        }
        check(tmp.length()>0 && cookie==site.cookie())
        meta.put("cover",art).put("subtitle",subtitle)
        if(tempSubs.isDirectory)meta.put("subtitles",tracks)
        val hashes=JSONObject()
        if(!seal)for((name,file) in attachments(key,meta,true)) {
            hashes.put(name,digest(file.inputStream()){progress(tmp.length(),-1)})
        }
        meta.put("attachmentHashes",hashes)
        val prepared=prepare(key,tmp,meta,seal){progress(tmp.length(),-1)}
        var attachmentPack:File?=null
        var published=false
        var remote:DocumentStage?=null
        try {
            remote=stageDocument(volumeId,prepared){progress(tmp.length(),-1)}
            if(seal)attachmentPack=prepareAttachments(key,meta,stagedAttachments){progress(tmp.length(),-1)}
            progress(tmp.length(),tmp.length())
            val latest=site.json("/api/progress?kind=$kind&id=$id",cookie=cookie)
            if(latest.getString("ContentVersion")!=record.getString("ContentVersion")){
                update(key,latest)
                throw IOException("下载期间源文件已变更，请重新下载")
            }
            synchronized(DownloadService.lock) {
                check(cookie==site.cookie() && volumeId==locationId(key) && seal==(encrypted || savedEntry(key)?.has("vault")==true))
                meta.put("record",latest)
                publish(key,prepared,meta,volumeId,remote)
                published=true
                tmp.delete();stamp.delete();checkpoint.delete();validator.delete();extras.deleteRecursively()
                clearPlainAttachments(key)
                pruneAttachmentVaults(key,attachmentPack)
                val images=File(directory,"$key.imageparts")
                if(!seal){
                    if(format=="chm")images.renameTo(File(directory,"$key.images"))
                    if(tempSubs.isDirectory)tempSubs.renameTo(File(directory,"$key.subs"))
                    if(art)coverPart.renameTo(cover(key))
                    if(subtitle)subPart.renameTo(subtitle(key))
                }
                images.deleteRecursively();tempSubs.deleteRecursively();coverPart.delete();subPart.delete()
            }
        } finally {
            if(prepared!=tmp.file)prepared.delete()
            if(!published){
                attachmentPack?.deleteRecursively()
                remote?.let {documents.remove(it.root,it.id)}
            }
        }
    }

    internal class StorageUnavailable:IOException("存储卷或所选目录不可用")

    private fun validTag(tag:String)=tag.length in 3..258 && tag.first()=='"' && tag.last()=='"' &&
        tag.substring(1,tag.length-1).all { it!='"' && it.code in 33..126 }

    private fun strongTag(c:java.net.HttpURLConnection):String? =
        c.getHeaderField("ETag")?.takeIf { validTag(it) }

    private fun saveValidator(file:File,c:java.net.HttpURLConnection) {
        if(c.responseCode==206)return
        val tag=strongTag(c)
        if(tag==null)file.delete() else file.writeText(tag)
    }

    private fun requestBytes(
        url:String,cookie:String,partial:DownloadPart,validator:File,resume:Boolean,legacyRange:Boolean,
        preparing:()->Unit
    ):Pair<java.net.HttpURLConnection,Long> {
        val target=url+(if('?' in url)"&" else "?")+"offline=1"
        val tag=if(resume)runCatching {validator.readText()}.getOrNull()?.takeIf {
            validTag(it)
        } else null
        var start=if(resume && (tag!=null || legacyRange)) partial.length() else 0L
        val began=android.os.SystemClock.elapsedRealtime()
        while(true) {
            val c=site.connect(target,cookie)
            var keep=false
            try {
                c.setRequestProperty("Accept-Encoding","identity")
                if(start>0){
                    c.setRequestProperty("Range","bytes=$start-")
                    if(tag!=null)c.setRequestProperty("If-Range",tag)
                }
                val status=c.responseCode
                if(status==202 && c.getHeaderField("X-Wacky-Preparing")=="1") {
                    if(android.os.SystemClock.elapsedRealtime()-began>2*60*60*1000L)throw IOException("等待离线转换超时")
                    val wait=c.getHeaderFieldInt("Retry-After",2).coerceIn(1,10)*1000L
                    c.disconnect()
                    preparing()
                    Thread.sleep(wait)
                    continue
                }
                if(start>0 && status==416) {partial.delete();validator.delete();start=0;continue}
                if(status==206) {
                    val range=Regex("bytes ([0-9]+)-([0-9]+)/([0-9]+)").matchEntire(c.getHeaderField("Content-Range").orEmpty())
                    val valid=start>0 && (tag==null && legacyRange || tag!=null && tag==strongTag(c)) &&
                        range?.destructured?.let { (first,last,total) ->
                            val end=last.toLongOrNull() ?: return@let false
                            end>=start && first.toLongOrNull()==start && total.toLongOrNull()?.let {it-1==end}==true &&
                                c.contentLengthLong==end-start+1
                        }==true
                    if(!valid) {
                        if(start==0L)throw IOException("无效的下载范围")
                        partial.delete();validator.delete();start=0;continue
                    }
                }
                keep=true
                return c to if(status==206)start else 0L
            } finally {if(!keep)c.disconnect()}
        }
    }

    // Serve only bundled reader assets and this reader's private downloads.
    // Network requests never fall through to the online origin in this mode.
    fun response(req:WebResourceRequest):WebResourceResponse {
        val path=req.url.path.orEmpty().removePrefix("/")
        val empty=WebResourceResponse("text/plain","UTF-8",404,"Not Found",emptyMap(),ByteArrayInputStream(byteArrayOf()))
        if (!site.owns(req.url) || ".." in path || req.method!="GET") return empty
        return runCatching {
            if(path.matches(Regex("api/book/[0-9]+/resource"))) {
                val key="book-"+path.split('/')[2]
                val index=req.url.getQueryParameter("index")?.toIntOrNull() ?: return empty
                if(entry(key)?.optString("format")!="chm") return empty
                val input=openAttachment(key,"image-$index")?.buffered() ?:return empty
                return WebResourceResponse(URLConnection.guessContentTypeFromStream(input) ?: "application/octet-stream",null,input)
            }
            if (path.startsWith("art/") || path.startsWith("sub/")) {
                val key=path.substringAfter('/')
                if(!valid(key)) return empty
                val art=path.startsWith("art/")
                val index=req.url.getQueryParameter("index")?.toIntOrNull()
                val name=if(art)"cover" else if(index==null)"subtitle" else "sub-$index"
                val source=openAttachment(key,name) ?:return empty
                WebResourceResponse(if(art) "image/jpeg" else "text/vtt",null,source)
            } else if (path.startsWith("local/")) {
                val key=path.removePrefix("local/")
                if (!valid(key)) return empty
                val meta=readMetadata(key)
                val format=meta.getString("format")
                val mime=LocalFormats.mime(format) ?: URLConnection.guessContentTypeFromName("item."+format) ?: "application/octet-stream"
                val size=meta.getLong("bytes")
                val part=req.url.getQueryParameter("part")?.toIntOrNull()
                val offsets=meta.optJSONArray("offsets")
                if(part!=null && offsets!=null) {
                    val start=offsets.getLong(part);val n=offsets.getLong(part+1)-start
                    require(n in 0..(32L shl 20))
                    val bytes=ByteArray(n.toInt());DataInputStream(open(key,start)).use {it.readFully(bytes)}
                    return WebResourceResponse("text/plain","UTF-8",ByteArrayInputStream(bytes))
                }
                val range=req.requestHeaders.entries.find { it.key.equals("Range",true) }?.value
                val start=range?.substringAfter("bytes=")?.substringBefore('-')?.toLongOrNull() ?: 0L
                val end=range?.substringAfter('-')?.toLongOrNull()?.coerceAtMost(size-1) ?: size-1
                if (start !in 0..end) return empty
                val input=open(key,start)
                val headers=mutableMapOf("Accept-Ranges" to "bytes","Content-Length" to (end-start+1).toString(),"Cache-Control" to "no-store")
                if (range!=null) headers["Content-Range"]="bytes $start-$end/$size"
                val bounded=object:FilterInputStream(input) {
                    var left=end-start+1
                    override fun read(bytes:ByteArray,off:Int,len:Int):Int {
                        if (left<=0) return -1
                        val n=super.read(bytes,off,minOf(left,len.toLong()).toInt())
                        if (n>0) left-=n
                        return n
                    }
                    override fun read():Int = if (left-- > 0) super.read() else -1
                }
                WebResourceResponse(mime,null,if (range==null) 200 else 206,if (range==null) "OK" else "Partial Content",headers,bounded)
            } else {
                if (!path.startsWith("vendor/") && path !in listOf("offline.html","documents.js","readingTools.js","readerZoom.js","autoScroll.js","offline.js","prose-reader.js","appearance.css")) return empty
                val mime=when(path.substringAfterLast('.')) {
                    "mjs","js" -> "text/javascript"
                    "css" -> "text/css"
                    "wasm" -> "application/wasm"
                    else -> URLConnection.guessContentTypeFromName(path) ?: "application/octet-stream"
                }
                WebResourceResponse(mime,"UTF-8",context.assets.open(path))
            }
        }.getOrDefault(empty)
    }
}
