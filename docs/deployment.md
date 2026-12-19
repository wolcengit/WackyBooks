# 部署与运维

[返回项目首页](../README.md) · [书库与阅读](libraries.md) · [账号与授权](authentication.md)

## Docker 与 NAS

[快速开始](../README.md#快速开始)使用预构建镜像 `registry.cn-hangzhou.aliyuncs.com/wolcen/wackybooks`，支持 `linux/amd64` 和 `linux/arm64`。请指定已发布的日期标签或带后缀的日期标签。镜像内置前端、CA 证书和用于读取 PDF 信息及生成封面的 Poppler 工具。当前 Dockerfile 还会安装 7-Zip、FFmpeg、FluidSynth 和 TimGM6mb 音色库。

如需从源码构建，在仓库根目录运行 `docker build -t wackybooks:local .`，然后跳过拉取步骤，使用 `wackybooks:local` 启动容器。普通源码构建的「关于」页面链接到 GitHub 下载。如需在局域网直接从站点获取安装包，使用[内嵌 APK 的发布流程](android.md#发布-apk)。

如果没有默认基础镜像仓库的访问权限，可指定 Docker Hub 的官方基础镜像构建同一版本。

```bash
docker build --build-arg GO_IMAGE=golang:1.25-bookworm --build-arg RUNTIME_IMAGE=alpine:3.23 -t wackybooks:local .
```

在 NAS 的容器管理界面创建容器时，使用以下映射。宿主机路径仅为示例，请按实际目录替换。

| 宿主机目录或卷 | 容器路径 | 权限 | 用途 |
| --- | --- | --- | --- |
| 命名卷 `wackybooks-data` | `/data` | 读写 | 持久化应用数据 |
| `/share/Books` | `/books` | 只读 | 图书库 |
| `/share/Music` | `/music` | 只读 | 音乐库 |
| `/share/Video` | `/video` | 只读 | 视频库 |

只挂载需要的目录。在网页中填写**容器路径**。容器以 `10001:10001` 运行，需要能遍历媒体目录并读取文件。如用宿主机目录代替命名卷，先为这个专用数据目录设置权限，勿在媒体目录上执行：

```bash
mkdir -p ./data
sudo chown 10001:10001 ./data
sudo chmod 700 ./data
```

将启动参数中的 `-v wackybooks-data:/data` 换成 `-v "$(pwd)/data:/data"`。已有实例请先迁移原数据，挂载空目录会进入首次初始化页面。

### 端口与反向代理

- 本机访问：`-p 127.0.0.1:8080:8080`。端口冲突时可改为 `-p 127.0.0.1:8090:8080`。
- 局域网访问：可把映射中的 `127.0.0.1` 换成 NAS 的局域网 IP。先限制为管理员可访问，完成 `Admin` 密码初始化后再开放给读者。
- 远程访问：建议使用 HTTPS 反向代理，从站点根路径转发整个服务。保留 `Host` 和 `Authorization`，正确设置 `X-Forwarded-Proto`，转发 `/api/`、`/opds` 及其子路径。音视频拖动需要代理支持 `Range` 请求和 `206 Partial Content` 响应。
- OPDS 设备密钥地址：`/opds/<设备密钥>` 及其子路径含有完整凭据，请在反向代理和监控系统中隐藏这些路径或关闭对应的访问日志。
- 使用 [MCP 服务](../README.md#mcp-服务)时，请转发 `POST /mcp` 并保留 `Authorization` 请求头。请勿记录密钥。

## 直接运行

在仓库根目录使用 Go 1.25 或更新版本，无需安装 Node.js。直接启动：

```bash
go run ./cmd/wackybooks
```

也可以构建独立可执行文件，指定端口和数据目录后启动：

```bash
CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags="-s -w" -o wackybooks ./cmd/wackybooks
WACKY_ADDR=127.0.0.1:8090 WACKY_DATA=./data ./wackybooks
```

示例访问地址为 `http://127.0.0.1:8090`。如需 PDF 元数据和封面，请在运行主机上安装 Poppler 的 `pdfinfo` 和 `pdftoppm`。在线阅读 CHM 需要 Linux 的 `/proc` 文件系统和支持 CHM 的 7-Zip，确保运行服务的账号能通过 `PATH` 调用 `7zz` 或 `7z`。缺少该工具时仍可扫描和下载 CHM。

## 媒体运行环境

TIFF/TIF、HEIC/HEIF、AVIF 和 SVG 的缩略图与预览依赖可执行的 `vips`，需启用 TIFF、libheif（HEVC 和 AV1 解码）、librsvg 和 WebP 输出。Docker 镜像已包含这些依赖。

直接运行时，在 Linux 上为服务账号提供 `/proc/self/fd` 和可执行的 `ffmpeg`、`ffprobe`。兼容播放需要相应的解码器以及 libx264、AAC、FLAC、libmp3lame 编码器。HDR 转 SDR 依赖 zscale 和 tonemap 滤镜，图片字幕使用 overlay。ISO 还需要支持 UDF 和 ISO 9660 的 `7zz` 或 `7z`。MIDI 需要 `fluidsynth`、可读的 SoundFont 和可写的临时目录，每路最多占用约 256 MiB 临时空间。

硬件加速用于完整转码的 H.264 编码，解码、字幕叠加和色调映射仍使用 CPU。服务首次检查时尝试编码一帧，结果缓存到重启。自动模式依次检查有设备的 VAAPI、QSV、NVENC。预检失败使用 CPU，播放时硬件编码失败，浏览器也会尝试软件转码。

例如，Linux 上使用 VAAPI 时，可在 `docker run` 的镜像名前添加以下参数。请按实际设备调整路径，并确保镜像内安装了与显卡匹配的用户态驱动，FFmpeg 构建包含相应编码器。本次测试的 Alpine 3.23 软件包提供 VAAPI 和 QSV 编码器。使用 NVIDIA 时，需要换用含 h264_nvenc 的 FFmpeg，并配置容器 GPU 访问和视频编码能力。

```bash
--device=/dev/dri/renderD128 --group-add="$(stat -c '%g' /dev/dri/renderD128)" -e WACKY_VIDEO_ACCEL=vaapi
```

## 环境变量

| 变量 | 直接运行 | Docker | 说明 |
| --- | --- | --- | --- |
| `WACKY_ADDR` | `127.0.0.1:8080` | `0.0.0.0:8080` | HTTP 监听地址 |
| `WACKY_PROGRESS_SYNC` | `1` | `1` | 设为 `0` 停止向新页面声明跨端同步协议，保留旧接口与已存数据 |
| `WACKY_NATIVE_AUDIO` | `1` | `1` | 设为 `0` 停用 Android 原生播放和播放凭据签发，改用网页音频 |
| `WACKY_DATA` | `data` | `/data` | 数据目录，相对路径以进程工作目录为准 |
| `WACKY_VIDEO_ACCEL` | `auto` | `auto` | 可选 `auto`、`cpu`、`vaapi`、`qsv`、`nvenc` |
| `WACKY_VIDEO_DEVICE` | `/dev/dri/renderD128` | 同左 | VAAPI 或 QSV 渲染设备路径 |
| `WACKY_SOUNDFONT` | 自动查找 | 自动查找 TimGM6mb | 自定义 MIDI 音色库的绝对路径，容器中需只读挂载 |
| `WACKY_LOG_LEVEL` | `INFO` | `INFO` | 日志级别，可选 `DEBUG`、`INFO`、`WARN`、`ERROR` |

## 备份、升级与恢复

1. 停止服务。使用示例容器时执行 `docker stop wackybooks`。备份整个 `WACKY_DATA` 目录或对应的卷，包括 `state.sqlite`、`device-keys.key` 和可能存在的 WAL 文件。原始媒体、封面及同名 JSON 在书库目录中，需要单独备份。
2. 记录当前版本、端口和挂载路径。直接部署时更新可执行文件；使用 Docker 时拉取新版本标签的镜像并重新创建容器，继续使用原数据卷和相同的容器内书库路径。
3. 启动时应用会自动[迁移数据库](database-schema.md#结构迁移)。网页会话保存在内存中，重启后需重新登录。检查书库、授权和阅读进度。升级到数据库版本 21 后，请按[音视频升级说明](audio-support.md#支持的文件格式)重扫媒体库。
4. 如需回退，先停服，再恢复升级前的完整数据目录和对应程序版本。不要用旧版本直接打开新版数据库。

**版本 21 升级提示**

如果有已停用的专用音频库、相关曲目或包含已停用格式的综合库，服务会先在数据目录生成 `state-before-v21-*.sqlite`。请预留一份数据库副本所需的空间。备份失败会中止升级。升级会移除这些专用库、没有剩余可用格式的综合库及相关授权，并清理已停用曲目的进度、收藏和标签关联。原始媒体文件会保留。备份含敏感信息，请妥善保管。

服务在数据目录中自动生成 `device-keys.key`，用于加密和解密设备密钥。恢复时请使用与数据库配套的文件。丢失该文件后，原设备仍可连接，再次复制时需补录原密钥。持有数据库和该文件的人可以还原已保存的设备密钥，请妥善保管备份。

数据库可能包含 LDAP 绑定密码、OIDC 客户端密钥和 AI 服务密钥。限制数据目录及备份的访问权限，不要将其作为书库挂载。

## 排查容器启动慢

使用默认的 `INFO` 日志级别，查看这次容器启动后的日志。容器名按实际部署替换。

```bash
started=$(docker inspect --format '{{.State.StartedAt}}' wackybooks)
printf '%s\n' "$started"
docker logs --timestamps --since "$started" wackybooks
```

1. 将开始部署的时间与 Docker 记录的 `StartedAt` 对照。两者间隔较长时，先检查镜像拉取、容器创建和卷挂载。
2. `startup_begin` 标记应用开始初始化。将它的 `time` 与 `StartedAt` 对照，并比较 Docker 日志时间戳与应用时间，判断延迟是否发生在初始化之前或日志采集期间。比较时注意时区。
3. `startup_stage` 的 `duration` 是各阶段独立耗时。`open_storage` 包括数据目录、SQLite 打开和结构迁移，`load_settings` 读取配置，`read_books` 读取并解析在线书目，`metadata` 处理旧版显示名和分类清理，`group_index` 建立首页和分类索引，`restore_ai` 恢复后台 AI 任务。若数据库打开或书目读取较慢，优先检查 `/data` 所在卷的延迟和磁盘负载。
4. `startup` 的 `duration` 统计从应用开始初始化到准备监听 HTTP 端口的总耗时，已包含上面的各阶段。用 `indexed_books` 核对恢复的书目数量。

## 常见问题

日志以键值对写入标准错误。Docker 使用 `docker logs -f wackybooks` 查看。排查时可将 `WACKY_LOG_LEVEL` 临时设为 `DEBUG`，重启服务后复现，完成后恢复默认级别。

| 现象 | 排查方法 |
| --- | --- |
| 书库为空 | 检查容器内目录、文件权限、书库类型及已选格式，再重扫该库。普通读者还需检查书库授权。 |
| 启动慢 | 服务启动时从 SQLite 恢复在线书目索引，不会自动遍历所有媒体目录。参见[排查容器启动慢](#排查容器启动慢)。 |
| 登录后等待时间长 | 在浏览器网络面板分别查看 `/api/session`、`/api/login` 和 `/api/catalog?view=home` 的耗时。用响应头 `X-Request-ID` 对应日志中的 `request_id`，比较 `duration`、`lock_wait` 和 `response_bytes`。 |
| 扫描异常 | 用 `task_id` 跟踪扫描任务；结合 `stage` 和 `cause` 判断失败阶段。音频扫描统计见 `audio_scan`。 |
| 换容器后要求重新初始化 | 先停服，核对原数据卷、挂载点和 `WACKY_DATA`，确认指向已有数据库。 |
