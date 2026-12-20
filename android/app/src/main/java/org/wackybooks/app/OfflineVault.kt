package org.wackybooks.app

import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import java.io.*
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/** Independent authenticated blocks allow seeking without a decrypted file on disk. */
internal object OfflineVault {
    private const val alias="wackybooks-offline-v1"
    internal const val block=256*1024
    internal const val overhead=12+16
    private val key:SecretKey by lazy {
        val store=KeyStore.getInstance("AndroidKeyStore").apply {load(null)}
        store.getKey(alias,null) as? SecretKey ?: KeyGenerator.getInstance("AES","AndroidKeyStore").run {
            init(KeyGenParameterSpec.Builder(alias,KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM).setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256).build())
            generateKey()
        }
    }
    private fun cipher()=Cipher.getInstance("AES/GCM/NoPadding")
    fun encrypt(binding:String,buffer:ByteArray,size:Int=buffer.size):ByteArray {
        val c=cipher();c.init(Cipher.ENCRYPT_MODE,key);require(c.iv.size==12)
        c.updateAAD(binding.toByteArray(Charsets.UTF_8))
        return c.iv+c.doFinal(buffer,0,size)
    }
    fun decrypt(binding:String,bytes:ByteArray):ByteArray {
        try {
            val c=cipher();c.init(Cipher.DECRYPT_MODE,key,GCMParameterSpec(128,bytes,0,12))
            c.updateAAD(binding.toByteArray(Charsets.UTF_8))
            return c.doFinal(bytes,12,bytes.size-12)
        } catch(e:Exception){throw IOException("无法解密离线文件",e)}
    }
    fun seal(source:InputStream,size:Long,dest:File,binding:String,progress:()->Unit={}) {
        source.use { input ->
            require(size>0)
            val data=DataInputStream(input)
            dest.outputStream().use { out ->
                val buffer=ByteArray(block);var offset=0L
                while(offset<size){
                    progress()
                    val n=minOf(size-offset,block.toLong()).toInt()
                    data.readFully(buffer,0,n)
                    out.write(encrypt("$binding:$size:$offset",buffer,n));offset+=n
                }
                out.fd.sync()
            }
        }
    }
    fun stream(file:File,binding:String,size:Long,start:Long)=stream(file.inputStream(),file.length(),binding,size,start)
    fun stream(input:FileInputStream,stored:Long,binding:String,size:Long,start:Long):InputStream {
        if(start !in 0..size || stored!=size+((size+block-1)/block)*overhead){
            input.close()
            throw IllegalArgumentException("离线文件长度无效")
        }
        return object:InputStream(){
            private val channel=input.channel
            private val dataInput=DataInputStream(input)
            private var pos=start
            private var data=ByteArray(0)
            private var base=-1L
            override fun read():Int {val b=ByteArray(1);return if(read(b,0,1)<0)-1 else b[0].toInt() and 255}
            override fun read(b:ByteArray,off:Int,len:Int):Int {
                if(len==0)return 0
                if(pos>=size)return -1
                val at=pos/block*block
                if(base!=at){
                    channel.position(at+at/block*overhead)
                    val encrypted=ByteArray(minOf(size-at,block.toLong()).toInt()+overhead)
                    dataInput.readFully(encrypted)
                    data=decrypt("$binding:$size:$at",encrypted);base=at
                }
                val from=(pos-base).toInt();val n=minOf(len,data.size-from)
                data.copyInto(b,off,from,from+n);pos+=n;return n
            }
            override fun close(){data.fill(0);input.close()}
        }
    }
}
