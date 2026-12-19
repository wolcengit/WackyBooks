package org.wackybooks.app

import org.json.JSONArray
import org.json.JSONObject
import java.io.*
import java.util.zip.*

/** Portable copies of imports. Server downloads and credentials never enter the archive. */
class DocumentArchive(private val shelf:OfflineShelf) {
    private val formats=setOf("txt","md","csv","epub","pdf","cbz","mobi","fb2")
    private val owner get()=shelf.scope
    fun write(stream:OutputStream):Int {
        val items=shelf.list()
        val files=JSONArray()
        for(i in 0 until items.length()){
            val item=items.getJSONObject(i)
            if(item.optString("kind")!="local")continue
            val bytes=shelf.size(item.getString("key"))
            files.put(JSONObject().put("id",item.getLong("id")).put("format",item.getString("format"))
                .put("title",item.getString("title")).put("size",bytes))
        }
        require(files.length() in 1..5000)
        ZipOutputStream(stream.buffered()).use { zip->
            zip.putNextEntry(ZipEntry("manifest.json"))
            val manifest=JSONObject().put("version",1).put("scope",owner).put("files",files).toString().toByteArray()
            require(manifest.size<=5_000_000);zip.write(manifest);zip.closeEntry()
            for(i in 0 until files.length()){
                val key="local-"+files.getJSONObject(i).getLong("id")
                zip.putNextEntry(ZipEntry(key))
                shelf.open(key).use {it.copyTo(zip,65536)}
                zip.closeEntry()
            }
        }
        return files.length()
    }
    // Stream only declared entries to internally generated paths. Existing imports win.
    fun read(stream:InputStream,active:()->Boolean):Int=ZipInputStream(stream.buffered()).use { zip->
        require(zip.nextEntry?.name=="manifest.json")
        val output=ByteArrayOutputStream();val buffer=ByteArray(65536)
        while(true){val n=zip.read(buffer);if(n<0)break;require(output.size()+n<=5_000_000);output.write(buffer,0,n)}
        val manifest=JSONObject(output.toString("UTF-8"))
        require(manifest.getInt("version")==1 && manifest.getString("scope")==owner)
        val files=manifest.getJSONArray("files");require(files.length() in 1..5000)
        val seen=mutableSetOf<Long>();var added=0
        for(i in 0 until files.length()){
            val item=files.getJSONObject(i);val id=item.getLong("id");val key="local-$id"
            val format=item.getString("format");val size=item.getLong("size")
            require(active() && id>0 && seen.add(id) && format in formats && zip.nextEntry?.name==key)
            val limit=if(format in listOf("txt","csv","md"))16L shl 20 else 512L shl 20
            require(size in 1..limit && size<shelf.importSpace()-(32L shl 20))
            val temp=shelf.partial(key);temp.parentFile!!.mkdirs()
            try {
                temp.outputStream().use { out->
                    var total=0L
                    while(true){val n=zip.read(buffer);if(n<0)break;total+=n;require(total<=size);out.write(buffer,0,n)}
                    check(total==size);out.fd.sync()
                }
                synchronized(DownloadService.lock){
                    check(active())
                    if(shelf.file(key)==null){shelf.finishImport(id,item.getString("title").take(180),format);added++}
                }
            } finally {temp.delete()}
        }
        added
    }
}
