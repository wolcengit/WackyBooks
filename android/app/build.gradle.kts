plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}
android {
    namespace = "org.wackybooks.app"
    compileSdk = 36
    defaultConfig {
        applicationId = "org.wackybooks.app"
        testInstrumentationRunner = "org.wackybooks.app.OfflineChecks"
        minSdk = 26
        targetSdk = 36
        val linkHost=providers.environmentVariable("WACKY_ANDROID_LINK_HOST").orNull.orEmpty()
        require(linkHost.isEmpty() || linkHost.matches(Regex("[a-z0-9-]+([.][a-z0-9-]+)+")))
        manifestPlaceholders["linksEnabled"]=linkHost.isNotEmpty().toString()
        manifestPlaceholders["linksHost"]=linkHost.ifEmpty {"disabled.invalid"}
        versionCode = 5
        versionName = "1.2.1"
    }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}
dependencies {
    implementation("androidx.webkit:webkit:1.14.0")
    implementation("androidx.browser:browser:1.8.0")
    implementation("androidx.media3:media3-exoplayer:1.6.1")
    implementation("androidx.media3:media3-session:1.6.1")
}

// Ship only the readers needed for disconnected use. Online pages always
// come from the selected WackyBooks server.
val readerAssets = tasks.register<Sync>("readerAssets") {
    from("../../frontend/src/styles") { include("appearance.css") }
    from("../../frontend/src/lib"){ include("readingTools.js","readerZoom.js","autoScroll.js") }
    from("../../internal/webui/dist") {
        include("vendor/pdfjs/**", "vendor/readers/pdf-compat.js", "vendor/readers/prose.js", "vendor/readers/foliate.js",
            "vendor/readers/markdown.js", "vendor/readers/csv.js", "vendor/readers/*LICENSE*", "prose-reader.js")
    }
    into(layout.buildDirectory.dir("readerAssets"))
}
android.sourceSets["main"].assets.srcDir(layout.buildDirectory.dir("readerAssets"))
tasks.named("preBuild") { dependsOn(readerAssets) }
