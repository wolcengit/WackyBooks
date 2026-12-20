package org.wackybooks.app

import java.io.*

/** A resumable download whose logical offsets refer to plaintext, even on disk encrypted. */
internal class DownloadPart(val file:File,private val binding:String?=null) {
    private data class Block(val start:Long,val offset:Long,val size:Int) {
        val end get()=offset+4+size+OfflineVault.overhead
    }
    private val blocks=ArrayList<Block>()
    private var size=0L
    init {
        if(binding!=null && file.isFile) {
            RandomAccessFile(file,"r").use {input->
                while(input.length()-input.filePointer>=4){
                    val offset=input.filePointer
                    val n=input.readInt()
                    require(n in 1..OfflineVault.block) {"离线下载临时文件损坏"}
                    val block=Block(size,offset,n)
                    if(block.end>input.length())break
                    blocks+=block;size+=n;input.seek(block.end)
                }
            }
        }
    }
    val sealed get()=binding!=null
    fun length()=if(binding==null)file.length() else size
    fun truncate(length:Long) {
        require(length in 0..length())
        if(binding==null)RandomAccessFile(file,"rw").use {it.setLength(length)}
        else {
            // Only completed chapters create checkpoints, at the end of a frame.
            while(blocks.isNotEmpty() && blocks.last().start>=length)blocks.removeAt(blocks.lastIndex)
            val last=blocks.lastOrNull()
            check(length==(last?.let {it.start+it.size} ?:0L))
            RandomAccessFile(file,"rw").use {it.setLength(last?.end ?:0L)}
            size=length
        }
    }
    fun delete() {file.delete();blocks.clear();size=0}
    fun sync()=RandomAccessFile(file,"rw").use {it.fd.sync()}
    fun output(append:Boolean):OutputStream {
        if(binding==null)return FileOutputStream(file,append)
        truncate(if(append)size else 0)
        return object:OutputStream(){
            private val out=FileOutputStream(file,true)
            private val buffer=ByteArray(OfflineVault.block)
            private var n=0
            override fun write(b:Int){buffer[n++]=b.toByte();if(n==buffer.size)flush()}
            override fun write(b:ByteArray,off:Int,len:Int){
                var from=off
                while(from<off+len){
                    val count=minOf(off+len-from,buffer.size-n)
                    b.copyInto(buffer,n,from,from+count);from+=count;n+=count
                    if(n==buffer.size)flush()
                }
            }
            override fun flush(){
                if(n==0)return
                val bytes=OfflineVault.encrypt("$binding:$size:$n",buffer,n)
                val block=Block(size,blocks.lastOrNull()?.end ?:0L,n)
                DataOutputStream(out).apply {writeInt(n);write(bytes)}
                blocks+=block;size+=n;n=0
            }
            override fun close(){
                try {flush();out.fd.sync()} finally {buffer.fill(0);out.close()}
            }
        }
    }
    fun input():InputStream {
        if(binding==null)return file.inputStream()
        return object:InputStream(){
            private val input=RandomAccessFile(file,"r")
            private var index=0
            private var data=ByteArray(0)
            private var pos=0
            override fun read():Int{
                val b=ByteArray(1)
                return if(read(b,0,1)<0)-1 else b[0].toInt() and 0xff
            }
            override fun read(b:ByteArray,off:Int,len:Int):Int{
                if(len==0)return 0
                if(pos==data.size){
                    if(index==blocks.size)return -1
                    val block=blocks[index++]
                    val bytes=ByteArray(block.size+OfflineVault.overhead)
                    input.seek(block.offset+4);input.readFully(bytes)
                    data=OfflineVault.decrypt("$binding:${block.start}:${block.size}",bytes);pos=0
                }
                val n=minOf(len,data.size-pos)
                data.copyInto(b,off,pos,pos+n);pos+=n
                return n
            }
            override fun close(){data.fill(0);input.close()}
        }
    }
}
