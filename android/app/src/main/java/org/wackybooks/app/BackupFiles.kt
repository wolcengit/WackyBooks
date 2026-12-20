package org.wackybooks.app

import java.io.*
import java.nio.ByteBuffer
import java.security.SecureRandom
import javax.crypto.Cipher
import javax.crypto.SecretKey
import javax.crypto.SecretKeyFactory
import javax.crypto.spec.GCMParameterSpec
import javax.crypto.spec.PBEKeySpec
import javax.crypto.spec.SecretKeySpec

/** Portable password-protected document archives. Ciphertext is authenticated before ZIP import. */
internal object BackupFiles {
    private val magic="WBDOC\u0001\r\n".toByteArray(Charsets.US_ASCII)
    private const val frame=64*1024
    private const val nonce=12
    private const val tag=16
    private const val iterations=600000
    private fun key(password:CharArray,salt:ByteArray):SecretKey {
        require(password.size in 1..128)
        val spec=PBEKeySpec(password,salt,iterations,256)
        try {
            val bytes=SecretKeyFactory.getInstance("PBKDF2WithHmacSHA256").generateSecret(spec).encoded
            try {return SecretKeySpec(bytes,"AES")}finally{bytes.fill(0)}
        } finally {spec.clearPassword()}
    }
    private fun additional(salt:ByteArray,index:Long,n:Int)=
        ByteBuffer.allocate(magic.size+salt.size+12).put(magic).put(salt).putLong(index).putInt(n).array()
    fun isEncrypted(input:BufferedInputStream):Boolean{
        input.mark(magic.size)
        val bytes=ByteArray(magic.size);var read=0
        while(read<bytes.size){
            val n=input.read(bytes,read,bytes.size-read)
            if(n<0)break
            read+=n
        }
        input.reset()
        return read==magic.size && bytes.contentEquals(magic)
    }
    fun encrypt(stream:OutputStream,password:CharArray):OutputStream {
        require(password.size in 10..128)
        val salt=ByteArray(16).apply {SecureRandom().nextBytes(this)}
        val secret=key(password,salt)
        val out=DataOutputStream(stream)
        out.write(magic);out.write(salt)
        return object:OutputStream() {
            private val data=ByteArray(frame)
            private var count=0
            private var index=0L
            private var closed=false
            private fun writeFrame(){
                val cipher=Cipher.getInstance("AES/GCM/NoPadding")
                cipher.init(Cipher.ENCRYPT_MODE,secret)
                val iv=cipher.iv.also {check(it.size==nonce)}
                cipher.updateAAD(additional(salt,index++,count))
                val value=cipher.doFinal(data,0,count)
                out.writeInt(count);out.write(iv);out.write(value);count=0
            }
            override fun write(b:Int){
                check(!closed)
                data[count++]=b.toByte()
                if(count==data.size)writeFrame()
            }
            override fun write(b:ByteArray,off:Int,len:Int){
                check(!closed)
                var from=off
                while(from<off+len){
                    val n=minOf(off+len-from,data.size-count)
                    b.copyInto(data,count,from,from+n);count+=n;from+=n
                    if(count==data.size)writeFrame()
                }
            }
            override fun close(){
                if(closed)return
                closed=true
                try {if(count>0)writeFrame();writeFrame();out.flush()}
                finally {data.fill(0);out.close()}
            }
        }
    }
    fun decrypt(stream:InputStream,password:CharArray):InputStream {
        val input=DataInputStream(stream)
        val header=ByteArray(magic.size).apply {input.readFully(this)}
        require(header.contentEquals(magic))
        val salt=ByteArray(16).apply {input.readFully(this)}
        val secret=key(password,salt)
        return object:InputStream(){
            private var data=ByteArray(0)
            private var offset=0
            private var index=0L
            private var finished=false
            override fun read():Int{
                val one=ByteArray(1)
                return if(read(one,0,1)<0)-1 else one[0].toInt() and 0xff
            }
            override fun read(b:ByteArray,off:Int,len:Int):Int {
                if(len==0)return 0
                if(finished)return -1
                if(offset==data.size) {
                    val n=input.readInt()
                    require(n in 0..frame)
                    val iv=ByteArray(nonce).apply {input.readFully(this)}
                    val ciphertext=ByteArray(n+tag).apply {input.readFully(this)}
                    val cipher=Cipher.getInstance("AES/GCM/NoPadding")
                    cipher.init(Cipher.DECRYPT_MODE,secret,GCMParameterSpec(128,iv))
                    cipher.updateAAD(additional(salt,index++,n))
                    data.fill(0)
                    data=cipher.doFinal(ciphertext);offset=0
                    if(n==0){
                        require(input.read()==-1) {"备份结束后有额外数据"}
                        finished=true
                        return -1
                    }
                }
                val n=minOf(len,data.size-offset)
                data.copyInto(b,off,offset,offset+n);offset+=n;return n
            }
            override fun close(){data.fill(0);input.close()}
        }
    }
    fun restore(stream:InputStream,password:CharArray,scratch:File,archive:DocumentArchive,active:()->Boolean):Int {
        // Verify the entire source before writing a single book. Keep the verified spool encrypted.
        val file=File.createTempFile("encrypted-backup-",".tmp",scratch)
        try {
            file.outputStream().use {copy->
                val mirrored=object:FilterInputStream(stream){
                    override fun read():Int=super.read().also {if(it>=0)copy.write(it)}
                    override fun read(b:ByteArray,off:Int,len:Int):Int=inStream().read(b,off,len).also {
                        if(it>0)copy.write(b,off,it)
                    }
                    private fun inStream()=`in`
                }
                decrypt(mirrored,password).use {verified->
                    val buffer=ByteArray(frame)
                    try {
                        while(verified.read(buffer)>=0)check(active() && scratch.usableSpace>32L*1024*1024)
                    } finally {buffer.fill(0)}
                }
            }
            check(active())
            return file.inputStream().buffered().use {sealed->
                decrypt(sealed,password).use {archive.read(it,active)}
            }
        } finally {file.delete()}
    }
}
