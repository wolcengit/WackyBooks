# Android 客户端与跨设备续读

各版本已交付的功能、开发中的改动和已知问题见[Android 功能状态与验收清单](android-roadmap.md)。

## 安装和连接

在手机浏览器登录，打开「账户菜单 → 关于 → 下载 Android 客户端」。随发布镜像提供的 APK 可直接从本站下载，支持断点续传。未内嵌安装包的站点显示 GitHub APK 链接，指向最新正式 Release 的 `WackyBooks.apk`。首次正式发布并上传附件后该链接才可用。标有「调试版 APK」的安装包仅用于内部测试。调试签名与正式签名不同，切换前先同步进度并备份导出文件，卸载调试版会清除离线书架。

1. 停止旧服务，备份整个 `WACKY_DATA` 目录，包括可能存在的 SQLite WAL 文件。用当前代码构建并启动 Go 服务，或部署包含相同改动的镜像。首次运行自动升级到 [数据库 v23](database-schema.md)。已有阅读位置、累计时长、收藏和播放进度保留。浏览器刷新旧标签后启用冲突保护。
2. Android 工程使用 JDK 17、Android SDK Platform 36 和 Gradle Wrapper。设置 `ANDROID_HOME` 或 `android/local.properties` 中的 `sdk.dir`。最低安装版本为 Android 8.0（API 26），建议更新 Android System WebView。首次构建需联网获取 Gradle 和依赖。
3. 在仓库根目录执行以下命令。调试包使用本机调试密钥，正式分发请在 Android Studio 使用自有长期密钥生成签名 APK，保留密钥以便以后覆盖安装。不要把密钥或密码提交到仓库。

```sh
cd android
./gradlew :app:assembleDebug :app:lintDebug
adb install -r app/build/outputs/apk/debug/app-debug.apk
```

4. 首次启动填写站点根地址，例如 `https://books.example.org`。手机上的 `127.0.0.1` 指向手机本身。若部署只绑定服务器回环地址，可用 HTTPS 反向代理。Android 模拟器可用 `adb reverse tcp:8080 tcp:8080` 访问开发机服务。局域网明文连接仅接受私有或回环 IPv4，需确认风险。HTTP 没有传输加密，建议使用可信 HTTPS。应用不会绕过证书错误。
5. 在同一服务登录同一读者账号。LDAP 与本地登录沿用网页流程。OIDC 使用系统浏览器，完成后点击「打开应用完成登录」。若系统没有打开应用，可以返回 App 输入浏览器显示的 8 位验证码，三分钟内有效，成功一次即失效。旧服务的系统浏览器登录不能自动登录 App。

## 进度和离线书架

在电脑浏览器、手机浏览器和 App 中连接同一站点、登录同一读者。音量、主题、字体、字号和播放队列留在本机。不同站点和登录来源的同名账号各自保存数据。

- PDF 按页恢复，可重排文字优先按 CFI 恢复。分块文本和 CHM 支持块号或章号与滚动比例。视频记录原片秒数，音频记录曲目内秒数。通常每 5 秒尝试保存，翻页、暂停和离开时也会提交。强制结束进程可能丢失最近一次尚未写入的操作。
- 「账户菜单 → 下载与同步」可查看待同步明细、失败原因、单条重试和最近记录。服务器确认后，其他设备才能看到新位置。打开阅读设置、收听历史或观看历史，可跳回当前文件版本最近 20 条以内的已保存位置。旧协议未记录的历史无法补录。
- 离线书架联网后补传进度、时长和笔记，按变更同步标签和收藏。连接 v0.0.5 或更新的服务端后，可在离线书架按已同步的自定义收藏清单筛选，也可将图书和音轨加入或移出这些清单。创建和删除清单在在线页面完成。同一文件有不同位置时可选服务器或本机，文件版本已经变化时不得用旧位置覆盖新版本。笔记冲突可以另存副本。清除应用数据会丢失未上传的记录。

### 下载与存储

> **v1.2.0 用户请保持已读自动清理关闭。** 分块 TXT 刚进入最后一块时可能被误判为已读，超过容量目标后可能被清理。开发版已修复此问题，仍待真机验证，详见[缺陷 B02](android-roadmap.md#已知缺陷与修复进度)。

在书架、音频或视频列表使用「多选」，勾选后可「跨页继续选」。在「下载与同步」中可以限制为 Wi-Fi 下载、设置 1 至 3 个并发任务和单任务限速，也可优先下载、暂停、重试或取消。普通原文件支持按版本和 Range 响应断点续传，分块文本和 CHM 正文从检查点恢复。使用 Android 开发版 v1.2.1 和服务端 v0.0.7 时，预览、转码主文件、封面、字幕和 CHM 插图也可校验续传。兼容转码在服务端后台生成，客户端断线或暂停后仍可继续生成。单个产物最多 2 GiB，空闲产物在 30 分钟后或缓存空间紧张时清理。服务端重启、生成失败或缓存清理后需重新生成。内容校验值变化时会重下该文件。使用旧服务端时，缺少校验值的生成文件和未完成附件会从头下载。网络故障最多自动重试 5 次。系统任务在进程退出或重启后按网络和系统调度恢复，用户强制停止、厂商省电策略或凭据过期可能延后恢复。

- 可分别开启本机在线收藏后下载、顺序播放预下载下一曲、登录后自动更新已变化文件。专辑页可订阅新增曲目，首次检查建立基线，后续在进入应用、恢复网络、扫描完成或手动检查时下载新增曲目。下载失败可在任务列表重试。
- 离线书架「管理」支持批量移除和重新下载。「存储管理」显示各卷占用、可用空间和预计可清理空间，可立即清理已完成的服务器副本，也可设置按时间或容量自动清理。自动清理默认关闭，保护导入、收藏、待同步、待更新和未完成的项目。清理后显示实际移除数量，保留项目导致超额时会提示。发现源文件变化时会标记旧副本，完成新文件校验后再替换。服务器明确返回无权访问或资源不存在时会移除相应缓存。
- 在离线书架点「管理」，勾选文件后可校验。开发版检查主文件、封面、字幕和 CHM 插图的摘要，旧副本可能缺少完整摘要。损坏或缺失的服务器副本可选择重新下载。存储卷不可用时请重新连接。本机导入件损坏或缺失时可从原件或备份重新导入。
- Android 11 及以上可在可用存储卷之间选择新下载的应用专属目录。原文件保留在原卷。元数据、封面、字幕、导入件使用内部存储。拔卡前请先清理卡上的下载，移除存储卡时应用不能访问或清除其中的副本。
- 「加密新下载和导入的主文件」默认关闭。开启后由 Android Keystore 保存本机密钥，按块使用 AES-GCM。下载完成前的临时文件、封面、CHM 附图、字幕、元数据、阅读记录和导出备份不在加密范围内。加密需要额外空间，已有文件需重新下载或重新导入。关闭后仍可读原加密文件。卸载或清除应用数据会丢失密钥，请先备份导入原件。

### 阅读、笔记和导入

- 离线支持 PDF、EPUB、TXT、CBZ、MOBI、AZW、AZW3、FB2、CHM、Markdown、CSV、文本预览和设备可解码的图片。DOCX、XLSX、PPTX、ODT、ODS、ODP 提供有限文本预览。新版服务可将书库内 CBR、CB7 和 CBT 转成 CBZ 后下载，断网也可翻页。CBR、CB7 及 xz 压缩的 CBT 需要服务端安装 7-Zip。此流程不支持加密归档，源文件和解压后的图片总量上限均为 96 MiB。书库中的 Office 可下载排版 PDF，部署方法见下文。
- 选中文字后用「记一笔」保存高亮，可选淡黄、薄荷绿或浅红，并在书签与笔记里重新设色。每条高亮记录一页或一章内的文字。没有文字层的扫描件不能直接选中正文。
- 阅读器的「设置」可调整亮度。浏览器只调暗阅读区，Android 支持屏幕亮度和跟随系统。PDF 可选择自动缩放、适合整页、适合页宽或实际大小，偏好保存在本机。
- 在阅读器的「设置」中把翻页手势设为「自定义点击区」，可将两侧宽度设为各占 10%–35%，并分别指定上一页、下一页或不操作。配置保存在当前浏览器或 App 内。
- CHM、Markdown 和分块文本优先恢复上次看到的正文，改变字号或屏宽后也可继续阅读。PDF 定位到页。正文位置或 CFI 失效时会提示，并按已有章节、页码或滚动比例恢复。旧进度只能按已有信息恢复，文件换版仍需确认新位置。
- 离线阅读器的「目录」可展开多级条目、查看当前章页和按编号跳转。PDF、电子书和 CHM 可使用内置目录，Markdown 使用正文标题。无内置目录时显示章页列表，从旧服务下载的 CHM 保留原章节列表。
- 阅读时用「查找」搜索可提取的正文，点结果跳转。一批最多显示 100 条，可点「继续搜索」查看后续结果。PDF 使用阅读器内置查找，扫描版 PDF 和纯图片需要先有文字层。
- 在离线书架点「导入文件」，也可从文件管理器使用「打开方式」或「分享」。支持 PDF、EPUB、TXT、Markdown、CSV、MOBI、FB2、AZW/AZW3、CBZ、未压缩或 gzip 压缩的 CBT，以及 PNG、JPEG、GIF、WebP。DOCX、XLSX、PPTX、ODT、ODS、ODP 为文本预览。MP4、WebM、MP3、M4A、WAV、FLAC、OGG 由本机播放器解码。TXT、Markdown、CSV 最大 16 MiB，其他为 512 MiB。导入件仅本机可见。可关联的文档在离线书架点「关联」，填写在线阅读链接中的图书编号。核对原文件字节一致后，可确认复制笔记和位置，原件保留。
- 阅读设置支持字体、行距、主题、自定义前景和背景色、页边距和翻页手势。本机可导入一个不超过 32 MiB 的 TTF、OTF、WOFF 或 WOFF2 字体。PDF 由 PDF.js 控制。摘录可跨文字节点高亮，依赖浏览器的高亮支持，跨章节或跨独立页面的摘录可能无法完整显示。
- EPUB、TXT、CHM 及能提取章节文字的 Foliate 文档支持跨章节搜索，最多列出 100 处。可编辑、检索笔记并导出 Markdown 或 TXT。朗读可选择已加载文字，或从本章开始连续朗读。普通 TXT 只有一个章节时从文首开始。Android 依赖系统语音引擎和语音包。可调整朗读或自动翻阅速度，离开阅读器会停止。

### Office 排版转换

启用后，书库里的 DOC、DOCX、RTF、XLS、XLSX、PPT、PPTX、ODT、ODS 和 ODP 可保存为离线 PDF。App 保留原文件的下载来源。PDF 保留转换后的插图、表格和分页，排版受服务器字体、电子表格打印范围及 LibreOffice 兼容性影响。源文件最大 48 MiB，PDF 最大 64 MiB。宏和活跃嵌入内容不运行，助手没有网络访问。浏览器的原件下载不变，未启用转换时新版 Office 仍使用文本预览。本机导入旧版 Office 可先在其他工具转成 PDF。

在 Linux 安装 LibreOffice Writer、Calc、Impress 和 Bubblewrap，并将 `WACKY_OFFICE_CONVERTER` 设为随仓库提供的 `tools/office-preview.sh` 的绝对路径。也可用 Docker 构建参数 `--build-arg WACKY_INSTALL_OFFICE=1` 安装依赖，并设置环境变量 `WACKY_OFFICE_CONVERTER=/usr/local/bin/wacky-office-preview`。运行账户和容器必须允许 Bubblewrap 创建隔离命名空间。如果运行环境不允许，请保持关闭或使用能提供等效隔离的转换助手。应用不会回退到未隔离转换。

### 音视频和投屏

原生听书支持在线、离线队列、继续收听、通知栏和锁屏封面、倍速及定时停止。自动输出优先使用版本一致的本地副本，CUE 等可能需要服务端转码。原生视频可使用直放、转封装、音频转码或兼容转码，播放失败会尝试兼容方式及网页回退。支持画中画、手势、音轨、字幕字号和多条离线文本字幕。在线图片字幕、字幕偏移和 HDR 转 SDR 取决于源文件和服务端转码能力。

新版 App 与服务端会在开始在线听书时保存曲目顺序。书库扫描后的新增曲目会在重新开始队列时加入，原队列中的不可用曲目会跳过。重开后可在音频页点「恢复播放队列」。单个队列最多保留 10000 首。

在原生视频「投屏」中可选择已连接的显示器、打开系统投屏设置，或搜索同一局域网的 DLNA 电视。确认设备后，手机仅中转当前视频，可暂停、继续、前后跳转 30 秒或停止。投屏期间保持播放页打开。DLNA 使用局域网明文 HTTP，限可信网络与设备。在线投送原片，离线投送下载版本。电视必须支持相应格式，选中的外挂字幕和实时转码不会随原片传输。未接入独立 Chromecast 协议。

### 账号、备份和设备

「下载与同步 → 全库书签与笔记」可搜索书名、摘录和笔记，编辑后可跳回对应位置。导出 Markdown 或 TXT 会包含当前搜索的全部结果，每次最多 64 MiB。旧版安卓的兼容导出最多 5 MB。

「下载与同步 → 账号与备份」可查看登录设备和注销其他会话。远程注销不会远程擦除已离线的手机。记录备份为 JSON，包含本机缓存的笔记、位置和待同步记录，最大 5 MB。导入原件另存为 ZIP。两份备份均为明文，请妥善保存。换机时登录同一站点和账号，先恢复文档，再恢复记录。仅补缺，不覆盖现有记录，不导入清理策略、下载任务或会话。服务器下载需重新下载。

退出时先尝试同步，再确认未完成的记录如何处理。退出会删除该账号的服务器下载和任务。询问是否删除本机导入件时选择「取消」可保留，重新登录原账号后可见。支持多配置文件的 WebView 能分别保留各站登录，否则切站需重新登录。启用应用锁时小组件隐藏敏感信息。长按应用图标可打开离线书架。

## 应用内更新

使用同一签名并递增版本号，通过 `./build.sh --local` 或含正式包的镜像构建生成更新元数据。更新说明来自 `android/release-notes.txt`。登录后自动检查一次，也可打开「关于 → 检查更新」。手动检查会忽略之前的跳过设置。本站更新支持断点续传。也可手动选择「从 GitHub 检查更新」，该请求不会携带本站登录凭据。应用下载 APK 后，核对大小、SHA-256、包名、版本号和签名证书，验证通过后请求用户授权并交由系统安装。未内嵌正式包或未携带元数据的旧服务器仍可使用普通下载链接。1.0.x 客户端首次升级需手动下载安装。

## 发布 APK

打包前在 `android/app/build.gradle.kts` 更新 Android 的 `versionName` 和递增的 `versionCode`。发布脚本使用 JDK 17、Android SDK Platform 36 和 Build Tools 35.0.0。可用 `ANDROID_JAVA_HOME` 指定 JDK 17，脚本也会查找本机 SDKMAN 安装的 JDK 17。SDK 目录依次取 `ANDROID_HOME`、`ANDROID_SDK_ROOT`、`$HOME/Android/Sdk`。其他工具版本可用 `ANDROID_BUILD_TOOLS` 指定。脚本在临时目录内嵌安装包，源码中的前端资源不包含 APK。

**首次发布**　仅在尚无正式签名时运行一次 `./build.sh --init-keystore`。脚本使用 OpenSSL 和 JDK 的 keytool，在 `~/.config/wackybooks/android-signing/` 创建 `release.p12` 和随机生成的 `password` 文件，别名为 `wackybooks`。已有目录不会被覆盖。请立即将整个目录加密备份到另一处安全位置。换机或重装后应恢复原目录，保持目录权限为 700，文件权限为 600。新建密钥无法覆盖安装旧密钥签名的版本。

| 在仓库根目录运行 | 产物与用途 |
| --- | --- |
| `./build.sh --local-debug` | 本机服务端内嵌调试 APK，供局域网测试，不推送 |
| `./build.sh --apk` | 生成签名的 `dist/android/WackyBooks.apk` 和 `WackyBooks.apk.sha256` |
| `./build.sh --local` | 在 `dist/android/` 同时生成正式 APK、内嵌该包的本机服务端及 `SHA256SUMS` |
| `./build.sh [--suffix 后缀]` | 校验正式 APK，内嵌到 amd64 和 arm64 镜像，按日期标签推送到镜像仓库 |
| `./build.sh --server-only [--suffix 后缀]` | 仅构建并推送服务端镜像，无需 Android SDK |

镜像标签默认为 `YYYYMMDD`。使用 `./build.sh --suffix rc1` 或 `./build.sh --server-only --suffix rc1` 时，标签为 `YYYYMMDD-rc1`。

**本地发布**　初始化后直接运行 `./build.sh --apk` 即可复用本机密钥。如果已有其他正式密钥，可同时提供密钥库绝对路径 `ANDROID_KEYSTORE`、别名 `ANDROID_KEY_ALIAS`、库密码 `ANDROID_STORE_PASSWORD` 和密钥密码 `ANDROID_KEY_PASSWORD`，优先于本机配置。若设置了 `WACKY_ANDROID_APK`，脚本直接使用指定的正式签名包。脚本校验签名、包名和调试标记，正式构建遇到未签名或可调试 APK 会终止。请勿把密钥、密码或安装包提交到 Git。

**GitHub Releases**　在仓库 Actions Secrets 中配置 `ANDROID_KEYSTORE_BASE64`（同一密钥库文件的 Base64）、`ANDROID_KEY_ALIAS`、`ANDROID_STORE_PASSWORD` 和 `ANDROID_KEY_PASSWORD`。使用本机初始化的密钥时，两项密码均取自 `password` 文件的首行。通过 GitHub 发布 Release 后，[Android 工作流](../.github/workflows/android-release.yml) 从对应标签构建、签名并上传 `WackyBooks.apk`、`WackyBooks.apk.sha256` 和 `WackyBooks.json`。工作流需要写入 Release 附件的权限，不覆盖已有同名附件。请在发布后核对工作流结果和附件。预发布版不作为「关于」的 GitHub 最新正式版下载目标。

### 可选的 HTTPS 唤起

通用安装包不绑定站点域名。如管理自己的 HTTPS 域名，可用 `WACKY_ANDROID_LINK_HOST=books.example.org ./build.sh --local` 同时构建绑定该域名的安装包和服务端。反向代理需放行 `/.well-known/assetlinks.json` 和 `/open/book/`。使用预制 APK 时须确保其已编入同一域名。浏览器仍可通过分享链接打开阅读页面，访问权限照常检查。

## 部署与回退

Go 与 Docker 继续使用已提交的前端产物，不依赖 Gradle。修改网页后在 `frontend` 运行 `npm ci && npm run build`。修改独立阅读器后在 `frontend/readers` 运行同样的命令。再构建 Go 和 APK。升级 PDF.js 时要保留查看器、渲染器和 worker 对 `pdf-compat.js` 的导入，并复测旧 WebView 的页面尺寸与工具栏。

服务端环境变量 `WACKY_NATIVE_AUDIO=0` 可停用原生音频，App 回退到网页播放。`WACKY_PROGRESS_SYNC=0` 停止向新页面声明同步及原生增强能力。重启服务并重新加载页面生效。开关不会删除数据或撤销迁移。旧程序无法打开 v23，降级时须停服并恢复升级前的数据目录，这会丢失备份之后的变更。

## 验证范围

分版本验证结果和待验收项目见[验证与发布记录](android-roadmap.md#第六阶段-验证与发布)。开发阶段使用 Chromium 桌面和移动视口及 Android 14 模拟器验证。最低安装版本不代表所有旧 WebView 都能运行新版阅读器。正式发布前应按[验收清单](android-design.md#7-交付顺序与验收)在目标设备验证实际身份提供方、硬件解码、后台电源策略、来电及蓝牙控制。


浏览器回归可从仓库根目录运行 `python3 frontend/tests/progress.py` 和 `python3 frontend/tests/android_offline.py`。后者模拟宿主消息，验证离线页面与阅读器。需要安装 Python Playwright 和 Chromium。使用独立模拟器运行原生下载测试：

```sh
cd android
./gradlew :app:assembleDebug :app:assembleDebugAndroidTest :app:lintDebug
adb install -r app/build/outputs/apk/debug/app-debug.apk
adb install -r app/build/outputs/apk/androidTest/debug/app-debug-androidTest.apk
adb shell am instrument -w org.wackybooks.app.test/org.wackybooks.app.OfflineChecks
```
