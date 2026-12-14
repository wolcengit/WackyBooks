# WackyBooks

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

WackyBooks 是一个自托管的电子书与音视频媒体库。把服务器或 NAS 上的目录添加为书库，就能在浏览器里阅读、听书、听音乐和看视频，也能通过 OPDS 把电子书下载到阅读器。原文件可以只读挂载。

Go 服务内嵌 Vue 3 前端，使用 SQLite 保存索引和个人数据，无需单独部署数据库或 Web 服务器。

## 主要功能

- **阅读与检索**：支持 EPUB、PDF、TXT、CHM 等格式，按目录、作者、出版社或系列浏览，跨库搜索，保存阅读进度、收藏清单和个人标签。
- **音乐与有声书**：按歌手、专辑或作品浏览，支持分卷排序、倍速播放、定时关闭和跨设备续听。
- **视频**：按书库和格式筛选 MP4、WebM，支持断点续播。
- **多用户**：按书库授权，支持本地账号、LDAP、OIDC 单点登录和 OPDS 设备密钥。
- **书目整理** 支持单独编辑书籍显示名称、用 AI 清理书名中的推广信息，以及批量修正、合并和撤销分类变更。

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
| 组织专辑和有声书章节、播放视频 | [音乐、有声书与视频](docs/audio-support.md) |
| 管理用户、配置 LDAP 或单点登录 | [账号与授权](docs/authentication.md) |
| 连接第三方电子书阅读器 | [OPDS 客户端](docs/opds.md) |
| 配置模型、审核和撤销建议 | [AI 书目治理](docs/ai-metadata.md) |
| 了解数据关系和升级路径 | [数据库结构](docs/database-schema.md) |

## 参与项目

欢迎通过 [GitHub Issues](https://github.com/wolcengit/WackyBooks/issues) 反馈问题或提出建议。开发环境、构建和测试步骤见[贡献指南](CONTRIBUTING.md)。参与讨论请遵守[行为准则](CODE_OF_CONDUCT.md)，安全问题请按[安全政策](SECURITY.md)私下报告。

## 许可证

WackyBooks 使用 [MIT 许可证](LICENSE)。随应用分发的第三方组件保留各自的[许可证声明](internal/webui/dist/vendor/readers/)。

## MCP 服务

支持 stdio 的 MCP 客户端可以分页浏览电子书、搜索书目和查看个人收藏。服务在客户端机器上运行，通过 OPDS 访问 WackyBooks，沿用设备密钥所属用户的书库权限。

在客户端机器上安装 uv，获取本仓库中的 `mcp/books.py`。登录 WackyBooks，在「个人中心 → OPDS 设备密钥」创建专用密钥。对于使用 `mcpServers` 的客户端，可添加以下配置，替换脚本绝对路径、站点地址和密钥后重新连接。远程站点请使用 HTTPS。

```json
{
  "mcpServers": {
    "wackybooks": {
      "command": "uv",
      "args": ["run", "--script", "/absolute/path/to/WackyBooks/mcp/books.py"],
      "env": {
        "WACKYBOOKS_URL": "http://127.0.0.1:8080",
        "WACKYBOOKS_OPDS_KEY": "<你的设备密钥>"
      }
    }
  }
}
```

首次启动时 uv 会安装脚本依赖。连接后可以让助手「搜索书名或作者中包含鲁迅的书」。
