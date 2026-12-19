package org.wackybooks.app

internal object LocalFormats {
    private val types = mapOf(
        "pdf" to "application/pdf", "epub" to "application/epub+zip",
        "txt" to "text/plain", "csv" to "text/csv", "md" to "text/markdown",
        "cbz" to "application/vnd.comicbook+zip", "cbt" to "application/x-cbt",
        "mobi" to "application/x-mobipocket-ebook", "fb2" to "application/x-fictionbook+xml",
        "azw" to "application/vnd.amazon.ebook", "azw3" to "application/x-mobi8-ebook",
        "docx" to "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
        "xlsx" to "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
        "pptx" to "application/vnd.openxmlformats-officedocument.presentationml.presentation",
        "odt" to "application/vnd.oasis.opendocument.text", "ods" to "application/vnd.oasis.opendocument.spreadsheet",
        "odp" to "application/vnd.oasis.opendocument.presentation",
        "png" to "image/png", "jpg" to "image/jpeg", "gif" to "image/gif", "webp" to "image/webp",
        "mp4" to "video/mp4", "webm" to "video/webm", "mp3" to "audio/mpeg",
        "m4a" to "audio/mp4", "wav" to "audio/wav", "flac" to "audio/flac", "ogg" to "audio/ogg",
    )
    fun mime(format:String)=types[format]
    fun image(format:String)=mime(format)?.startsWith("image/")==true
    fun audio(format:String)=mime(format)?.startsWith("audio/")==true
    fun media(format:String)=mime(format)?.let { it.startsWith("audio/") || it.startsWith("video/") }==true
    fun limit(format:String)=when {
        format !in types -> 0L
        format in setOf("txt","md","csv") -> 16L shl 20
        else -> 512L shl 20
    }
    fun resolve(name:String?,mime:String?):String? {
        val extension=name?.substringAfterLast('.', "")?.lowercase().orEmpty()
        val format=when(extension){"jpeg"->"jpg";"markdown"->"md";"m4v"->"mp4";else->extension}
        if(format in types)return format
        // Providers may label any unknown file as plain text or binary.
        if(extension.isNotEmpty())return null
        return types.entries.firstOrNull { it.value==mime?.substringBefore(';')?.trim()?.lowercase() }?.key
    }
}
