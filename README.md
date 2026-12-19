# WackyBooks

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

WackyBooks 是一个自托管的电子书与音视频媒体库。把服务器或 NAS 上的目录添加为书库，就能在电脑浏览器、手机浏览器和 Android 应用里阅读、听音乐和看视频，也能通过 OPDS 把电子书下载到阅读器。原文件可以只读挂载。

Go 服务内嵌 Vue 3 前端，使用 SQLite 保存索引和个人数据，无需单独部署数据库或 Web 服务器。

## 主要功能

- **阅读与检索**：支持 EPUB、PDF、TXT、CHM 等格式，按目录、作者、出版社或系列浏览，跨库搜索，保存阅读进度、收藏清单和个人标签。
- **书库类型** 支持综合库、图书库、漫画库、音频库、视频库和图片库。新建综合库默认选择全部格式，可按组调整。Markdown、AsciiDoc、源码、RTF 和 Office 文件归入“其他”。CBZ 可在线阅读，CBR、CB7、CBT、RTF 和 Office 文件可收录和下载。
- **图片** 可按时间、地区、设备和文件夹浏览。扫描 JPEG 时读取 EXIF，按拍摄月份归类，缺失时使用文件修改时间。地区默认使用保留一位小数的 GPS 坐标。可用同名 JSON 覆盖信息，例如 `照片.jpg` 对应的 `照片.json` 可填写 `{"Date":"2025-04-02","Region":"浙江","Device":"相机 A"}`。
- **音频**：收录 MP3、FLAC、APE、MIDI 等 34 种扩展名，支持 CUE 分轨、自动直放或转码、多碟排序、倍速播放、定时关闭和跨设备续听。
- **视频**：支持 MKV、AVI、MP4、本地 M3U8、ISO 和 BDMV 目录等 39 种类型，可切换音轨、加载文本或图片字幕、断点续播，并可启用硬件编码和 HDR 转 SDR。
- **多用户**：按书库授权，支持本地账号、LDAP、OIDC 单点登录和 OPDS、MCP 设备密钥。
- **书目整理** 支持单独编辑书籍显示名称、用 AI 清理书名中的推广信息，以及批量修正、合并和撤销分类变更。

## Android 与跨设备进度

登录后选择「账户菜单 → 关于 → 下载 Android 客户端」。带安装包的发布镜像可在局域网直接下载 APK，单独构建的服务端提供 GitHub Releases 下载入口。普通 Go 和 Docker 构建无需 Android SDK。

三端连接同一台服务、使用同一读者账号，即可接力阅读、听书和观看视频。Android 复用站点界面，支持批量离线下载、后台听书、原生视频和画中画。账户菜单的「下载与同步」可查看任务、待同步数量和本机设置。「关于」可检查本站和 GitHub 发布的 Android 更新。离线书架支持收藏标签同步、可选主文件加密、连续朗读和备份恢复。详见[Android 功能状态与验收清单](docs/android-roadmap.md)。

首次升级请备份整个数据目录，数据库将自动迁移到 v23。升级后刷新所有浏览器旧标签。详见 [Android 构建、安装与使用](docs/android.md) 和 [三端同步设计](docs/android-design.md)。

## 快速开始

安装 Docker 后，直接拉取预构建镜像。请将示例中的 `TAG` 替换为实际发布的标签，格式为 `YYYYMMDD` 或 `YYYYMMDD-后缀`。

```bash
TAG=20261213  # 示例日期，请替换为已发布的标签
IMAGE="registry.cn-hangzhou.aliyuncs.com/wolcen/wackybooks:${TAG}"
docker pull "$IMAGE"
mkdir -p books
docker run -d --name wackybooks \
  -p 127.0.0.1:8080:8080 \
  -v wackybooks-data:/data \
  -v "$(pwd)/books:/books:ro" \
  "$IMAGE"
```

1. 把电子书放到宿主机的 `books/` 目录。已有书库可在启动前将命令中的 `$(pwd)/books` 换成书库绝对路径。
2. 在本机打开 [WackyBooks](http://127.0.0.1:8080)，按提示为 `Admin` 设置密码。首次启动没有默认密码，请在开放访问前完成初始化。
3. 进入「书库管理 → 新增书库」，选择「图书库」，填写名称和容器内目录 `/books`。保存后自动扫描，完成后从侧栏打开书库。

示例仅允许本机访问。使用 NAS、需要远程访问或想直接运行 Go 程序，请看[部署与运维](docs/deployment.md)。

## 文档

| 任务 | 指南 |
| --- | --- |
| 配置容器、升级、备份或排查日志 | [部署与运维](docs/deployment.md) |
| 添加书库、查看支持格式、修正封面和书目 | [书库与阅读](docs/libraries.md) |
| 整理音乐专辑、播放视频 | [音乐与视频](docs/audio-support.md) |
| 管理用户、配置 LDAP 或单点登录 | [账号与授权](docs/authentication.md) |
| 连接第三方电子书阅读器 | [OPDS 客户端](docs/opds.md) |
| 配置模型、审核和撤销建议 | [AI 书目治理](docs/ai-metadata.md) |
| 了解数据关系和升级路径 | [数据库结构](docs/database-schema.md) |

## MCP 服务

WackyBooks 内置只读 MCP 服务，支持分页浏览电子书、搜索书目和查看个人收藏。客户端使用 Streamable HTTP 连接，无需安装 Python、uv 或本地脚本。

在「个人中心 → OPDS 与 MCP 设备密钥」为助手创建专用密钥，点击设备旁的「复制 MCP」，将配置粘贴到客户端。已有设备也可以在这里再次复制，详见[设备管理](docs/opds.md#设备管理)。手动配置时，请替换示例中的站点域名和设备密钥。

```json
{
  "mcpServers": {
    "wackybooks": {
      "url": "https://wackybooks.example.com/mcp",
      "headers": { "Authorization": "Bearer <你的设备密钥>" }
    }
  }
}
```

远程连接请使用 HTTPS。配置包含完整设备密钥，请妥善保管。助手只能查询密钥所属用户可见的书目。连接后可以试试「搜索鲁迅的书」或「列出我的收藏」。

## 参与项目

登录后，打开右上角的账户菜单，选择「关于」即可查看当前版本、使用文档、项目源码和许可证。

欢迎通过 [GitHub Issues](https://github.com/wolcengit/WackyBooks/issues) 反馈问题或提出建议。开发环境、构建和测试步骤见[贡献指南](CONTRIBUTING.md)。参与讨论请遵守[行为准则](CODE_OF_CONDUCT.md)，安全问题请按[安全政策](SECURITY.md)私下报告。

## 许可证

WackyBooks 使用 [MIT 许可证](LICENSE)。随应用分发的第三方组件保留各自的[许可证声明](internal/webui/dist/vendor/readers/)。
