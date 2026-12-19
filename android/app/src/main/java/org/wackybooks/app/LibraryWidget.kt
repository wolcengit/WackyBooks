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
        if(intent.action=="org.wackybooks.TOGGLE"){
            if(!context.getSharedPreferences("sites",0).getBoolean("lock",false))PlaybackService.toggleWidget(context)
        }else super.onReceive(context,intent)
    }
    companion object {
        fun refresh(context:Context){
            val manager=AppWidgetManager.getInstance(context)
            val ids=manager.getAppWidgetIds(android.content.ComponentName(context,LibraryWidget::class.java))
            if(ids.isNotEmpty())LibraryWidget().onUpdate(context,manager,ids)
        }
    }
    override fun onUpdate(context:Context,manager:AppWidgetManager,ids:IntArray) {
        val view=RemoteViews(context.packageName,R.layout.library_widget)
        val prefs=context.getSharedPreferences("sites",0)
        val label=if(!prefs.getBoolean("lock",false) && prefs.contains("reader"))prefs.getString("widget",null) else null
        view.setTextViewText(R.id.resume,label ?: "继续阅读")
        val book=prefs.getString("last-read",null)?.substringAfter('/')?.toLongOrNull()
        val origin=prefs.getString("origin",null);val reader=prefs.getString("reader",null)
        val art=if(label!=null && book!=null && origin!=null && reader!=null)runCatching {
            val cover=OfflineShelf(context,Site(origin),reader).cover("book-$book")
            if(!cover.isFile)null else {
                val opts=android.graphics.BitmapFactory.Options().apply{inJustDecodeBounds=true}
                android.graphics.BitmapFactory.decodeFile(cover.path,opts)
                opts.inJustDecodeBounds=false;opts.inSampleSize=(maxOf(opts.outWidth,opts.outHeight)/96).coerceAtLeast(1)
                android.graphics.BitmapFactory.decodeFile(cover.path,opts)
            }
        }.getOrNull() else null
        view.setViewVisibility(R.id.art,if(art==null)android.view.View.GONE else android.view.View.VISIBLE)
        view.setImageViewBitmap(R.id.art,art)
        val state=if(prefs.getBoolean("lock",false))null else PlaybackService.widgetState(context)
        view.setViewVisibility(R.id.toggle,if(state==null)android.view.View.GONE else android.view.View.VISIBLE)
        view.setTextViewText(R.id.toggle,if(state==true)"暂停" else "播放")
        view.setOnClickPendingIntent(R.id.toggle,PendingIntent.getBroadcast(context,301,Intent(context,LibraryWidget::class.java).setAction("org.wackybooks.TOGGLE"),PendingIntent.FLAG_IMMUTABLE))
        for((id,action) in mapOf(R.id.resume to "org.wackybooks.RESUME",R.id.offline to "org.wackybooks.OFFLINE")) {
            val intent=Intent(context,MainActivity::class.java).setAction(action)
            view.setOnClickPendingIntent(id,PendingIntent.getActivity(context,id,intent,PendingIntent.FLAG_IMMUTABLE))
        }
        manager.updateAppWidget(ids,view)
    }
}
