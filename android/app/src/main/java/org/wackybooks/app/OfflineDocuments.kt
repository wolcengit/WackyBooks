package org.wackybooks.app

import android.content.Context
import android.net.Uri
import android.os.ParcelFileDescriptor
import android.provider.DocumentsContract as Docs
import java.io.File
import java.io.FileInputStream
import java.io.IOException
import java.security.MessageDigest
import java.util.UUID

/** A persisted directory grant scoped to the shelf that selected it. */
internal class OfflineDocuments(private val context:Context,private val scope:String) {
    data class Root(val tree:Uri,val label:String)
    private val store=context.getSharedPreferences("offline-directories",0)
    private val resolver=context.contentResolver

    fun remember(tree:Uri):String {
        require(tree.scheme=="content" && Docs.isTreeUri(tree))
        require(granted(tree))
        val root=requireNotNull(resolve(tree))
        val id="directory-"+MessageDigest.getInstance("SHA-256").digest(root.tree.toString().toByteArray())
            .joinToString(""){"%02x".format(it)}
        check(store.edit().putString(scope+id,tree.toString()).commit())
        return id
    }

    fun selected():Map<String,Root> {
        val grants=resolver.persistedUriPermissions.filter {it.isReadPermission && it.isWritePermission}.map {it.uri}.toSet()
        return store.all.mapNotNull { (key,raw)->
            if(!key.startsWith(scope) || raw !is String)return@mapNotNull null
            val tree=Uri.parse(raw)
            if(tree !in grants)return@mapNotNull null
            resolve(tree)?.let {key.removePrefix(scope) to it}
        }.toMap()
    }
    private fun granted(uri:Uri)=resolver.persistedUriPermissions.any {it.uri==uri && it.isReadPermission && it.isWritePermission}
    private fun resolve(tree:Uri):Root?=runCatching {
        resolver.query(rootUri(tree),arrayOf(Docs.Document.COLUMN_DISPLAY_NAME,Docs.Document.COLUMN_FLAGS),null,null,null)
            ?.use {
                if(!it.moveToFirst() || it.getInt(1) and Docs.Document.FLAG_DIR_SUPPORTS_CREATE==0)null
                else Root(tree,it.getString(0)?.take(100) ?: "所选目录")
            }
    }.getOrNull()
    private fun rootUri(tree:Uri)=Docs.buildDocumentUriUsingTree(tree,Docs.getTreeDocumentId(tree))
    fun uri(root:Root,document:String)=Docs.buildDocumentUriUsingTree(root.tree,document)
    fun bytes(root:Root,document:String):Long?=runCatching {
        resolver.query(uri(root,document),arrayOf(Docs.Document.COLUMN_SIZE),null,null,null)?.use {
            if(it.moveToFirst() && !it.isNull(0))it.getLong(0).takeIf {n->n>0} else null
        }
    }.getOrNull()
    fun open(root:Root,document:String):FileInputStream {
        val fd=resolver.openFileDescriptor(uri(root,document),"r") ?:throw IOException("无法打开所选目录中的文件")
        return ParcelFileDescriptor.AutoCloseInputStream(fd)
    }
    fun store(root:Root,input:File,checkpoint:()->Unit):String =
        input.inputStream().use {store(root,it,checkpoint)}
    fun store(root:Root,input:FileInputStream,checkpoint:()->Unit):String {
        val dest=Docs.createDocument(resolver,rootUri(root.tree),"application/octet-stream","WackyBooks-${UUID.randomUUID()}.data")
            ?:throw IOException("无法在所选目录创建文件")
        val id=Docs.getDocumentId(dest)
        try {
            val fd=resolver.openFileDescriptor(uri(root,id),"rwt") ?:throw IOException("无法写入所选目录")
            ParcelFileDescriptor.AutoCloseOutputStream(fd).use {out ->
                val buffer=ByteArray(256*1024)
                while(true){
                    checkpoint()
                    val n=input.read(buffer)
                    if(n<0)break
                    out.write(buffer,0,n)
                }
                out.fd.sync()
            }
            return id
        } catch(e:Exception){remove(root,id);throw e}
    }
    fun remove(root:Root,id:String):Boolean=runCatching {Docs.deleteDocument(resolver,uri(root,id))}.getOrDefault(false)
    fun clear(){store.edit().apply {store.all.keys.filter {it.startsWith(scope)}.forEach {remove(it)}}.apply()}
}
