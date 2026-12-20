package org.wackybooks.app

import android.app.PendingIntent
import android.appwidget.AppWidgetManager
import android.appwidget.AppWidgetProvider
import android.content.Context
import android.content.Intent
import android.widget.RemoteViews

@androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)
class LibraryWidget:AppWidgetProvider() {
    override fun onReceive(context:Context,intent:Intent){
        when(intent.action){
            "org.wackybooks.TOGGLE" -> PlaybackService.widgetCommand(context,"toggle")
            "org.wackybooks.PREVIOUS" -> PlaybackService.widgetCommand(context,"previous")
            "org.wackybooks.NEXT" -> PlaybackService.widgetCommand(context,"next")
            else -> super.onReceive(context,intent)
        }
    }
    companion object {
        fun refresh(context:Context){
            val manager=AppWidgetManager.getInstance(context)
            val ids=manager.getAppWidgetIds(android.content.ComponentName(context,LibraryWidget::class.java))
            if(ids.isNotEmpty())LibraryWidget().onUpdate(context,manager,ids)
        }
    }
    override fun onUpdate(context:Context,manager:AppWidgetManager,ids:IntArray) {
        for(id in ids)manager.updateAppWidget(id,views(context,manager.getAppWidgetOptions(id)
            .getInt(AppWidgetManager.OPTION_APPWIDGET_MIN_WIDTH)<250))
    }
    override fun onAppWidgetOptionsChanged(context:Context,manager:AppWidgetManager,id:Int,options:android.os.Bundle){
        onUpdate(context,manager,intArrayOf(id))
    }
    internal fun views(context:Context,compact:Boolean):RemoteViews {
        val view=RemoteViews(context.packageName,R.layout.library_widget)
        val prefs=context.getSharedPreferences("sites",0)
        val label=if(!prefs.getBoolean("lock",false) && prefs.contains("reader"))prefs.getString("widget",null) else null
        view.setTextViewText(R.id.resume,label ?: "继续阅读")
        val book=prefs.getString("last-read",null)?.substringAfter('/')?.toLongOrNull()
        val origin=prefs.getString("origin",null);val reader=prefs.getString("reader",null)
        val art=if(label!=null && book!=null && origin!=null && reader!=null)runCatching {
            val shelf=OfflineShelf(context,Site(origin),reader)
            val opts=android.graphics.BitmapFactory.Options().apply{inJustDecodeBounds=true}
            shelf.openAttachment("book-$book","cover")?.use {android.graphics.BitmapFactory.decodeStream(it,null,opts)}
            opts.inJustDecodeBounds=false;opts.inSampleSize=(maxOf(opts.outWidth,opts.outHeight)/96).coerceAtLeast(1)
            shelf.openAttachment("book-$book","cover")?.use {android.graphics.BitmapFactory.decodeStream(it,null,opts)}
        }.getOrNull() else null
        view.setViewVisibility(R.id.art,if(art==null)android.view.View.GONE else android.view.View.VISIBLE)
        view.setImageViewBitmap(R.id.art,art)
        val state=PlaybackService.widgetState(context)
        view.setViewVisibility(R.id.transport,if(state==null)android.view.View.GONE else android.view.View.VISIBLE)
        view.setViewVisibility(R.id.offline,if(compact && state!=null)android.view.View.GONE else android.view.View.VISIBLE)
        view.setTextViewText(R.id.toggle,if(state?.playing==true)"暂停" else "播放")
        for((id,enabled) in mapOf(R.id.previous to (state?.previous==true),R.id.next to (state?.next==true))){
            view.setBoolean(id,"setEnabled",enabled)
            view.setFloat(id,"setAlpha",if(enabled)1f else .35f)
        }
        for((id,action) in mapOf(R.id.toggle to "TOGGLE",R.id.previous to "PREVIOUS",R.id.next to "NEXT")){
            val command=Intent(context,LibraryWidget::class.java).setAction("org.wackybooks.$action")
            view.setOnClickPendingIntent(id,PendingIntent.getBroadcast(context,id,command,PendingIntent.FLAG_IMMUTABLE))
        }
        for((id,action) in mapOf(R.id.resume to "org.wackybooks.RESUME",R.id.offline to "org.wackybooks.OFFLINE")) {
            val intent=Intent(context,MainActivity::class.java).setAction(action)
            view.setOnClickPendingIntent(id,PendingIntent.getActivity(context,id,intent,PendingIntent.FLAG_IMMUTABLE))
        }
        return view
    }
}
