package org.wackybooks.app

import android.content.Context
import android.util.Base64
import android.util.Log

/** Persist native listening updates with the app's Keystore key. Old JSON remains readable. */
internal class PendingAudio(context:Context) {
    private val prefs=context.getSharedPreferences("pending-audio",0)
    private val prefix="vault:"
    fun keys()=prefs.all.keys
    fun entries(owner:String)=prefs.all.asSequence().filter {it.key.startsWith(owner)}
        .mapNotNull { (key,value)->(value as? String)?.let { decode(key,it) }?.let { key to it } }
    fun get(key:String)=prefs.getString(key,null)?.let {decode(key,it)}
    fun contains(key:String)=prefs.contains(key)
    fun set(key:String,value:String,durable:Boolean=false):Boolean {
        val payload=OfflineVault.encrypt("pending-audio:$key",value.toByteArray(Charsets.UTF_8))
        val edit=prefs.edit().putString(key,prefix+Base64.encodeToString(payload,Base64.NO_WRAP))
        return if(durable)edit.commit() else {edit.apply();true}
    }
    fun remove(key:String,durable:Boolean=false):Boolean {
        val edit=prefs.edit().remove(key)
        return if(durable)edit.commit() else {edit.apply();true}
    }
    private fun decode(key:String,value:String):String? {
        if(!value.startsWith(prefix))return value
        return runCatching {
            OfflineVault.decrypt("pending-audio:$key",Base64.decode(value.removePrefix(prefix),Base64.NO_WRAP))
                .toString(Charsets.UTF_8)
        }.onFailure {Log.w("WackyBooks","Unable to read pending listening progress",it)}.getOrNull()
    }
}
