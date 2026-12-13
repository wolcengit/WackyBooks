# WackyBooks

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

WackyBooks 是一个自托管电子书库。它扫描服务器上的书籍目录，提供网页书架、在线阅读、收藏和按书库授权。后端使用 Go，Vue 3 前端已随服务打包。

## 项目状态

项目仍在持续开发中，功能和配置可能随版本调整。使用前请阅读本文中的部署和数据备份说明。

## 文档导航

- [贡献指南](CONTRIBUTING.md)：提交问题、开发和提交变更的流程。
- [行为准则](CODE_OF_CONDUCT.md)：项目协作中的基本规范。
- [安全政策](SECURITY.md)：报告安全问题的方式。
- [MIT 许可证](LICENSE)：软件的使用和分发条款。
- [设计文档](docs/design/)：早期需求与实现方案参考，可能与当前实现不同。

项目地址：[github.com/wolcengit/WackyBooks](https://github.com/wolcengit/WackyBooks)。问题反馈和功能建议请通过 GitHub Issues 提交。

## 快速开始

需要 Go 1.25 或更新版本。Linux 上可选装 Poppler 的 `pdfinfo` 和 `pdftoppm`，用于读取 PDF 元数据和生成封面。使用 Docker 时镜像已内置这些工具。

在项目根目录运行以下命令。

```bash
go run ./cmd/wackybooks
```

1. 在浏览器打开 `http://127.0.0.1:8080`，按页面提示设置本地 `Admin` 的密码。
2. 进入「后台管理 → 新增书库」，填写书库名称和服务器上可读的绝对目录，例如 `/srv/books`。
3. 在左侧选择书库，通过目录树浏览。书籍有增删时，在后台点击「重新扫描」。

## 构建和运行单文件

在项目根目录执行以下命令，生成并启动适用于当前操作系统和 CPU 架构的可执行文件。前端资源已内嵌，部署时可以只复制二进制文件。

```bash
CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags="-s -w" -o wackybooks ./cmd/wackybooks
./wackybooks
```

在 Linux 上可设置 `GOOS=linux` 和 `GOARCH=amd64` 或 `GOARCH=arm64`，为对应架构交叉编译。运行时可指定监听地址和数据目录。下面的示例在本机端口 `8090` 启动。

```bash
WACKY_ADDR=127.0.0.1:8090 WACKY_DATA="./data" ./wackybooks
```

前台运行时按 `Ctrl+C` 停止。相对数据目录以启动程序时所在的目录为基准，部署时可使用绝对路径来固定数据位置。

## OPDS 阅读器

部署新版服务后，在支持 OPDS 1.x 的阅读器中添加自定义目录：

1. 名称填写 WackyBooks，地址填写 `https://books.example.com/opds`，将域名换成手机可以访问的服务地址。不要使用手机自己的 `127.0.0.1`。
2. 推荐登录网页，在「个人中心 → OPDS 设备密钥」为每台设备创建独立密钥。阅读器选择 HTTP Basic，用户名填写固定值 `apikey`，密码填写刚生成的完整密钥。密钥仅显示一次，遗失后请撤销并重新创建。
3. 从「全部图书」「按书库浏览」或「我的收藏」选择图书，下载后在客户端阅读。支持 OpenSearch 的客户端还可搜索书名、作者等。书目按系统每页数量分页，同一作品的各文件分别列出。

请使用 HTTPS。反向代理需保留 `Host` 和 `Authorization`，设置 `X-Forwarded-Proto` 并转发整个 `/opds` 路径及其子路径。请勿将密码放进地址。OPDS 提供 EPUB、PDF、TXT、MOBI、AZW、AZW3、FB2、CBZ 和 Markdown 原文件，不转码，实际可读格式取决于客户端。客户端本地阅读进度不会同步到网页端。

每个用户最多可创建 20 个密钥，只能访问 OPDS，不可登录网页或调用管理接口。支持请求头 `Authorization: Bearer <密钥>`，不接受 URL 中的密钥。密钥不随网页退出或密码修改失效，可在个人中心逐个撤销。账号被停用或书库授权被收回后，后续请求按最新权限处理。LDAP 和 OIDC 用户也可在网页登录后创建密钥；密钥按本地授权访问，不继承 LDAP 或 OIDC 临时管理员角色，不会每次请求都联系外部身份提供方。

原有 HTTP Basic 账号密码方式仍支持已初始化的 Admin、本地读者和已通过网页登录的 LDAP 账号（使用与网页相同的登录名）。

## 后端日志

日志以键值对输出到标准错误。启动时通过 `WACKY_LOG_LEVEL` 设置级别，支持 `DEBUG`、`INFO`（默认）、`WARN`、`ERROR`。例如：

    WACKY_LOG_LEVEL=DEBUG ./wackybooks

默认记录启动、登录、管理配置变更、扫描任务及异常。普通请求耗时达到 1 秒或初始锁等待达到 250 毫秒时告警；正文和下载不按传输总耗时告警。日常轮询、进度保存、正常缺失封面及客户端取消请求仅在调试模式下记录。

在浏览器网络面板取响应头 `X-Request-ID`，按 `request_id` 检索日志。查看 `stage` 和 `cause` 定位失败阶段和错误类别，按 `task_id` 跟踪扫描。调试模式额外记录每次 API 请求和各书库遍历统计；排查结束后建议恢复默认级别。

## 项目结构

| 目录 | 用途 |
| --- | --- |
| `cmd/wackybooks/` | Go 可执行程序入口和运行配置 |
| `internal/server/` | HTTP API、书库扫描、认证、SQLite 存储和后端测试 |
| `internal/webui/` | Go 静态资源处理和嵌入部署，`dist/` 保存生产资源 |
| `frontend/` | Vue 3 源码、Vite 配置和浏览器阅读器 |
| `docs/` | 项目文档 |

## Vue 3 前端开发

前端入口为 `frontend/src/main.js`，`App.vue` 组织页面布局和共享状态。页面放在 `views/`，共享组件放在 `components/`，会话、搜索、阅读和管理等业务逻辑放在 `composables/`。

使用 Node.js 22.12 或更新版本，在项目根目录执行：

```bash
cd frontend
npm ci
npm run dev
```

Vite 开发服务器默认监听 `127.0.0.1:5173`（也可通过终端输出的地址访问），并将 API 和阅读器资源转发到 `http://127.0.0.1:8080`。请同时启动 Go 服务。后端使用其他地址时，可为 Vite 设置 `WACKY_FRONTEND_BACKEND`。

修改前端后，在 `frontend/` 运行 `npm run build`，并将 `internal/webui/dist/` 中更新的生产资源随源码提交。Go 和 Docker 构建直接嵌入这些静态文件，构建 Go 二进制时无需安装 Node.js。

## Docker

### 构建和启动容器

构建镜像并启动容器。示例把当前目录下的 `books` 挂载为只读书库，并将应用状态保存在 Docker 卷中。

```bash
mkdir -p books
docker build -t wackybooks .
docker run -d --name wackybooks \
  -p 127.0.0.1:8080:8080 \
  -v wackybooks-data:/data \
  -v "$(pwd)/books:/books:ro" \
  wackybooks
```

进入后台添加书库时填写容器内的路径 `/books`。镜像使用 UID 和 GID `10001` 运行，宿主机上的书库文件需对该用户可读，目录需可遍历。运行镜像基于 Alpine，包含系统 CA 证书和用于 PDF 元数据及封面的 Poppler 工具。

首次启动且 `/data` 为空时没有默认管理员密码。打开页面后使用用户名 `Admin`，并按页面提示设置管理员密码（8–72 字节）；后续登录使用自己设置的密码。Docker 命名卷可直接用于首次启动。

容器内监听 `0.0.0.0:8080`，示例将它发布到宿主机的 `127.0.0.1:8080`。如果宿主机端口已被占用，可将端口映射改为 `-p 127.0.0.1:8090:8080`，然后访问 `http://127.0.0.1:8090`。

```bash
docker logs -f wackybooks
docker stop wackybooks
docker start wackybooks
```

如需把状态直接保存到宿主机目录，可将 `-v wackybooks-data:/data` 替换为 `-v "$(pwd)/data:/data"`。首次使用时可这样创建目录并授予容器用户 `10001:10001` 读写权限：

```bash
mkdir -p ./data
sudo chown 10001:10001 ./data
sudo chmod 700 ./data
```

如果目录中已有状态文件，也要确保容器用户 `10001:10001` 可读写这些文件。重建容器时使用同一个卷或宿主机目录即可继续读取已有状态。

### 用 Docker 导出单文件

如需通过 Docker 仅导出内嵌前端的 Linux 单文件，可构建 `binary` 阶段。产物为 `dist/wackybooks`。

```bash
docker buildx build --target binary --output type=local,dest=dist .
```

在架构匹配的 Linux 主机上运行导出的文件。

```bash
./dist/wackybooks
```

## 书库管理

管理员可在「书库管理」查看书库、出版社、作者、系列和个人标签的书籍数量。同一书库内，目录和主文件名相同的不同格式合计为一本。各分类支持独立搜索和翻页。

编辑出版社、作者或系列时，修改会应用到所有书库中当前匹配的书籍，并同步更新搜索索引。保存时若提示名称已存在，可更换名称，或勾选「合并」再点击「确认合并」，将原分类并入已有分类。合并后同一书库内的同一作品只计一次，重复署名自动去重。合并无法撤销。

出版社、作者和系列管理支持批量操作。勾选首列可跨页选择，表头复选框只控制当前页，修改搜索条件会清空选择。点击「合并」并输入目标名称，可合并到新分类、已有分类或选中的某一项。

单条或批量删除出版社、作者或系列时，关联书籍会分别归入「未知出版社」「未知作者」或「未知系列」，不会删除书籍。合著书籍会保留其他作者。批量删除会跳过未知分类本身。

修改保存在数据库中，不写入书籍或同名 JSON；重扫时仅对原文件中仍匹配的原始名称生效。标签只管理当前账号的个人标签，删除标签不会删除书籍。

## 浏览和阅读

- 通过「超级搜索」在有权访问的书库中查询书名、作者、出版社、系列、主题、简介、语言、标识符、日期和文件路径。可以按书库和格式筛选，按书名或收藏人数排序。
- 首页分别显示最近阅读和最近新增的最多 10 本书。最近新增按书籍文件修改时间排序。
- 点击封面在线阅读，阅读页可下载原文件。最近阅读显示上次阅读时间、进度和累计时长。时长按阅读页在前台且窗口处于焦点的时间估算，阅读中约每 15 秒保存一次。
- 每条收藏清单记录保存收藏时间。一本书被同一读者加入多个清单时，收藏人数只计一次。

| 格式 | 渲染库 | 异常处理 |
| --- | --- | --- |
| PDF | PDF.js（Apache-2.0） | 损坏或解析失败时提示预览失败 |
| EPUB、TXT | Prose Reader（MIT） | EPUB 损坏时停止渲染并显示提示 |
| CSV | Papa Parse（MIT）与 Vue 表格 | 首行作为列名，每页 50 行，非法 CSV 显示提示 |
| JSON、JSONL、YAML、TOML、INI、PROPERTIES，以及 Java、C/C++、C#、Go、Python、JavaScript/JSX、TypeScript/TSX、Rust、Shell、SQL、HTML、CSS | Shiki（MIT） | 解析或高亮失败时原样显示文本 |
| PNG、JPG、JPEG、GIF、BMP、WebP | Viewer.js（MIT） | 支持缩放、平移、旋转、全屏和翻转，加载失败时显示占位提示 |

书库只收录以上格式。数据库升级会将其他格式的已有索引标记为离线，保留文件及历史记录。
已有书库重新扫描后会收录新增支持的源码文件。

本软件是纯只读阅读器，不支持编辑修改，也不支持 Office 文档。

| 格式 | 渲染库 | 图片支持 | 异常处理 |
| --- | --- | --- | --- |
| PDF | PDF.js（Apache-2.0） | 原生支持 | 损坏或解析失败时提示预览失败 |
| EPUB / TXT | @prose-reader/core（MIT） | EPUB 内置图片 | 损坏 EPUB 提示文件损坏并停止 |
| MOBI / AZW / AZW3 / FB2 / CBZ | foliate-js（MIT） | 支持提取内嵌图片 | DRM、损坏或异常文件提示无法打开 |
| Markdown（md） | marked（MIT） | 支持 Markdown 图片 | 解析异常时原样展示文本 |
| CSV | Papa Parse + Vue 表格组件（MIT） | 不支持 | 解析失败时提示不是合法 CSV |
| JSON、JSONL、YAML、TOML、INI、PROPERTIES 及 Java、C++、C#、Go、Python、JS、TS、Rust | Shiki（MIT） | 不支持 | 识别失败时关闭高亮并展示原文 |
| PNG、JPG、JPEG、GIF、BMP、WebP | Viewer.js（MIT） | 支持缩放、平移、旋转和全屏 | 加载失败时显示占位提示 |
| MP4 / WebM | Video.js（Apache-2.0） | 不适用 | 编码不支持或损坏时提示无法播放，H.265 和 AV1 取决于浏览器 |

CBR 漫画包暂不支持。视频优先使用 H.264 + AAC 的 MP4，WebM 由浏览器原生解码能力决定。

浏览器渲染库随应用打包。修改阅读器依赖后，在 `frontend/readers` 目录运行 `npm ci` 和 `npm run build` 更新打包资源。

### 封面和元数据

WackyBooks 可读取 EPUB 内置元数据和封面，以及 PDF 自定义文档属性或 XMP 中的系列名称。自定义封面可放在书籍同目录下，使用相同的主文件名和 `.jpg`、`.jpeg`、`.png` 或 `.webp` 后缀。

扫描时会保存书籍元数据。可用同名 JSON 补充或覆盖元数据，其他可选字段包括 `Description`、`Language`、`Identifier` 和 `Date`。同名且含有效元数据字段的 JSON 会作为附件。没有用作元数据或封面的 JSON 和图片可以作为独立条目阅读。下面是 `山间来信.epub` 对应的 `山间来信.json` 示例。

```json
{
  "Title": "山间来信",
  "Authors": ["林青"],
  "Publisher": "示例出版社",
  "Series": "山地纪行",
  "Subjects": ["山地", "旅行"]
}
```

修改元数据后，在后台重新扫描书库。

## 登录与书库授权

系统启动、登录和主页数据请求的逐步说明见 [系统启动、登录与主页数据流](docs/startup-login-home-flow.md)。

| 登录名 | 认证方式 |
| --- | --- |
| `Admin` | 本地管理员 |
| 已存在的本地用户名 | 本地读者 |
| 其他用户名 | LDAP 开启时交给目录验证，支持短用户名或完整登录名 |

本地账户名不能包含 `@`。Admin 和本地读者优先，即使已停用或密码错误，也不会改用 LDAP 验证。

在「后台管理 → 用户管理」可以新增本地读者、重置本地密码、启用或停用账户。LDAP 用户首次成功登录后会出现在列表中。

在用户行点击「书库授权」，勾选允许访问的书库并保存。普通用户默认未授权，Admin 可访问全部书库。服务端会立即执行授权变更，读者刷新页面即可更新书库列表。书库改名保留授权，更换目录后需要重新授权。

## LDAP / Active Directory

用本地 Admin 进入「后台管理 → LDAP 配置」。认证流程参考 [Gitea LDAP](https://github.com/go-gitea/gitea/tree/main/services/auth/source/ldap)。网页和 OPDS 账号密码登录使用同一目录配置。只查询当前用户，不同步整个目录。

| 认证方式 | 登录流程 |
| --- | --- |
| LDAP（绑定 DN） | 以服务账号或匿名身份在用户搜索基准 DN 下查找唯一用户，再以该用户的真实 DN 验证密码。勾选「以搜索账号读取用户属性和组信息」后，先用搜索身份读取属性和检查组，再验证用户密码 |
| LDAP（直接绑定） | 按用户 DN 模板绑定，无需服务账号。使用完整 DN 时可留空搜索基准，使用 UPN 时需要基准 DN 来查找真实用户。绑定后仍会校验过滤器和读取用户属性。保存此模式将清除服务账号和密码 |

| 配置项 | 填写方式 |
| --- | --- |
| 主机、端口 | 填写主机名或 IP，不带协议和端口。多个主机用逗号分隔，共用协议和端口。仅在连接失败时切换主机 |
| 安全协议 | 建议使用 StartTLS（通常 389）或 LDAPS（通常 636），私有 CA 可填 PEM。明文 LDAP 会传输未加密的密码 |
| 用户过滤器 | `(uid=%s)` 按登录名查找；AD 可用 `(sAMAccountName=%s)` 或 `(userPrincipalName=%s)`。重复引用同一登录名可用 `%[1]s` |
| 用户标识属性 | 默认 `dn`。也支持 `entryUUID`、`objectGUID` 等唯一属性。已有用户请保持原属性，避免关联到新的读者身份 |
| 允许登录域 | 留空可用短用户名。填 `example.org` 后需使用 `reader@example.org`；模板可用 `%u` 取短名、`%d` 取域名 |
| 组限制 | 可选。设置组搜索基准和组过滤器（如 `(cn=readers)`）。组成员属性和用户成员标识常用 `member` / `dn`，POSIX 组可用 `memberUid` / `uid`。组过滤器留空表示需要属于范围内至少一个组 |
| 管理员过滤器 | 留空不授予管理员权限。设置后，用户条目匹配此过滤器即获得系统管理员权限。OPDS 设备密钥仍按本地授权访问，不实时查询目录组成员关系 |
| 超时 | 默认 8 秒，范围 1 到 60 秒 |

**QNAP 示例**：如果用户的实际 DN 是 `uid=reader,ou=people,dc=example,dc=org`，可以选直接绑定，模板填写 `uid=%s,ou=people,dc=example,dc=org`，用户搜索基准与允许登录域留空，过滤器填写 `(uid=%s)`，登录名填写 `reader`。若实际 DN 使用 `cn`，请按真实 DN 调整模板；若 DN 无法按登录名构造，请选绑定 DN 模式。

「测试连接」在直接绑定模式只验证连接，在绑定 DN 模式还检查服务账号和搜索基准。填写测试账号及密码后使用「测试登录」验证完整流程。服务账号绑定报 49 时，先核实服务账号的完整 DN 和密码，此时尚未执行用户搜索。

旧配置在读取时转换为绑定 DN 模式，保留原标识属性及搜索身份。旧过滤器的 `{username}`、`{user}`、`{domain}` 分别转换为 `%s`、`%u`、`%d`。更换主机、端口、协议、CA 或绑定 DN 后，需要重新输入服务账号密码。

## OIDC / SSO

本地管理员登录「后台管理」，在「OIDC / SSO 配置」填写身份提供方信息。Casdoor 等支持 OpenID Connect Discovery 的服务可直接使用。

| 配置项 | 说明 |
| --- | --- |
| Issuer | 身份提供方声明的 issuer 地址，需与发现文档一致 |
| 回调地址 | 浏览器可访问的站点绝对地址，路径固定为 `/api/oidc/callback`。需要与身份提供方登记的 Redirect URI 完全一致 |
| Client ID / Client Secret | 在身份提供方创建的 OIDC 应用凭据 |
| Scopes | 空格分隔的 scope，留空时使用 `openid profile email` |
| 管理员 Claim / 值 | 可选。配置后，ID Token 中该 claim 匹配指定值的用户会获得管理员权限。未配置时，OIDC 用户是普通读者 |

先点「测试发现文档」验证 issuer 和端点，再保存并启用。登录页会显示单点登录入口。首次成功登录的 OIDC 用户会加入用户列表，默认没有书库授权。用户唯一标识由 issuer 和 subject 共同生成，因此同一身份提供方中的邮箱变更不会产生新账户。

登录使用 Authorization Code Flow，并校验 state、nonce、PKCE 和 ID Token。生产环境应使用 HTTPS，并在身份提供方将回调地址登记为精确匹配的 Redirect URI。

已注册用户更换标识方式，或在 DN 模式下更改该用户在目录中的 DN，会产生新的用户记录，需要重新授权。

## 运行配置与数据

| 环境变量 | 直接运行默认值 | Docker 默认值 | 用途 |
| --- | --- | --- | --- |
| `WACKY_ADDR` | `127.0.0.1:8080` | `0.0.0.0:8080` | HTTP 监听地址 |
| `WACKY_DATA` | `data` | `/data` | 状态文件所在的可写目录 |

### `WACKY_DATA` 文件说明

程序启动时会创建数据目录及 `state.sqlite`。应用使用纯 Go SQLite 驱动，继续支持 `CGO_ENABLED=0` 单文件构建。

| 文件 | 用途 |
| --- | --- |
| `state.sqlite` | 账户、书库授权、LDAP 配置、书籍元数据、阅读记录、收藏清单和收藏时间 |
| `state.sqlite-journal` | SQLite 事务期间可能生成的回滚日志 |

数据库文件权限为 `0600`，包含 LDAP 和 OIDC 客户端密钥。登录会话保存在内存中，服务重启后需重新登录。原始书籍、封面和同名元数据文件保存在各书库目录中。

### SQLite 表结构

当前数据库结构版本为 `10`（`PRAGMA user_version`）。首次启动时直接创建当前表结构。建表语句见 [storage_sqlite.go](internal/server/storage_sqlite.go)。

| 表 | 整数主键与关联 | 用途 |
| --- | --- | --- |
| `settings` | 固定 `id=1` | 管理员密码哈希、LDAP 配置和 OIDC 客户端配置 |
| `libraries` | `id` | 书库名称、目录、排序和对外标识 |
| `readers` | `id` | 读者对外标识及收藏清单初始化状态 |
| `users` | `id` 关联 `readers.id` | 本地、LDAP 和 OIDC 账号 |
| `grants` | `id`，授权组合唯一 | 用户的书库访问授权 |
| `books` | `id`，`library_id` 关联书库 | 书籍元数据、搜索索引和扫描状态 |
| `book_renames` | `book_id`、`kind`、`original` 联合主键 | 书目名称修正记录 |
| `reading` | `id`，读者与书籍组合唯一 | 阅读位置、进度、最近阅读时间和累计时长 |
| `lists` | `id`，同一读者的清单名称唯一 | 读者的收藏清单 |
| `favorites` | `id`，清单与书籍组合唯一 | 清单中的书籍、收藏时间和顺序 |

- `public_key` 是书库、读者和书籍的唯一文本标识。书库和书籍 API 使用整数 ID，书库的 public_key 用于保持扫描标识稳定。内置管理员的读者 `public_key` 使用空字符串。
- 历史书籍即使暂时无法扫描，也保留其收藏和阅读记录。书籍重新出现后会复用原有整数 ID。
- 阅读位置从 `0` 开始，表示页索引、章节索引或滚动像素位置。
- `opened_ms` 和 `added_ms` 使用 Unix 毫秒时间戳。`duration_ms` 是累计时长，单位为毫秒。
- `books_library` 索引覆盖 `(library_id, active)`，`favorites_book` 索引覆盖 `(book_id, list_id)`。收藏人数查询对同一本书的 `reader_id` 去重，同一读者添加到多个清单时只计一人。

### 备份与恢复

停止服务后，备份 `WACKY_DATA` 目录和各书库目录。恢复时，将备份的数据目录和书库放回目标实例，保留读写权限。如果使用 Docker，恢复后的书库应挂载到数据库记录的容器内路径。

## 设计参考

- [早期需求和页面布局](docs/requirement.md)

## 许可证

本项目基于 [MIT License](LICENSE) 发布。
