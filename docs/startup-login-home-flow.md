# 系统启动、登录与主页数据流

本文按当前代码说明浏览器打开网站、用户登录、进入主页和主页书目加载的完整过程。主要入口位于 `cmd/wackybooks/main.go`，后端启动位于 `internal/server/server.go`，前端会话逻辑位于 `frontend/src/composables/useSession.js`。

## 一、服务进程启动

1. `cmd/wackybooks/main.go` 读取 `WACKY_ADDR` 和 `WACKY_DATA`。默认监听 `127.0.0.1:8080`，默认数据目录为启动工作目录下的 `data/`。
2. `server.Run` 创建数据目录，打开 `state.sqlite`。数据库文件权限设置为 `0600`，SQLite 启用外键和 5 秒 busy timeout，并要求启用 WAL。
3. `initializeStorage` 读取 `PRAGMA user_version`，按版本创建或迁移表结构。正常当前数据库版本是 7。新库创建 settings、libraries、readers、users、books、grants、reading、lists 和 favorites 表及索引。
4. `loadSettings` 从数据库装入管理员密码哈希、LDAP/OIDC 设置、每页书籍数、书库配置和读者账户/授权。书库的 `formats` 字段也在此读取。
5. `restoreBookIndex` 从 `books` 表读取所有 `active=1` 且绑定书库的书籍记录，解码书籍 metadata，并在内存建立 `s.books` 索引。它根据书库路径和已索引书籍路径重建目录树 `s.directories`。这个过程只读数据库，不遍历书库磁盘，也不会自动启动扫描。
6. 启动 HTTP mux，API 请求交给 `s.api`，其他路径由嵌入式静态文件服务提供。

启动阶段读取的是配置和 SQLite 中已有的活动书目索引，不会读取原始书籍正文、封面图片或书库全量目录。PDF、图片等封面在浏览器请求封面接口时单独读取。

## 二、浏览器显示登录页

1. 浏览器请求 `/`，Go 静态文件服务返回 `internal/webui/dist/index.html`。HTML 引用 Vite 生成的哈希 CSS 和 JavaScript 文件，并加载读者工具样式。
2. 浏览器下载并执行 Vue bundle，`frontend/src/main.js` 创建 Vue 应用并挂载到 `#app`。
3. `App.vue` 创建会话、路由、搜索、书架、弹窗、用户、书库、系统设置和阅读器 composables。此时这些状态主要是空值和初始默认值，尚未加载书目数据。
4. `useSession` 的 `onMounted` 调用 `loadSession()`，向 `/api/session` 发送 GET。此接口读取当前请求的会话 Cookie，并从内存检查会话有效期，同时返回 setup、LDAP 和 OIDC 开关状态。
5. 未登录时 `/api/session` 通常返回 `authenticated=false`。前端把 `ready` 设为 true，显示登录表单。如果首次启动没有管理员密码，表单进入设置管理员密码模式。

此阶段没有请求 `/api/catalog`，也没有书籍、收藏、阅读记录或封面数据。

## 三、点击登录

前端 `login()` 使用 `task()` 设置 `busy=true`，并向 `/api/login` POST `{username,password}`。服务端处理顺序如下。

1. API middleware 读取请求体，在登录请求上取得写锁和服务状态锁，并记录请求 ID、锁等待和总耗时日志。
2. 本地登录按用户名查找 Admin 或本地读者。含 `@` 的名称会走 LDAP 流程。本地密码使用 PBKDF2-HMAC-SHA256、600,000 次迭代进行校验。
3. 首次设置管理员密码时，服务端校验密码长度、生成随机 salt、计算哈希并将新设置写入 SQLite。
4. 验证成功后，服务端创建一个有效期 24 小时的内存 Session，设置 `wacky_session` Cookie，返回 username、admin 和 source。密码不会返回给浏览器。
5. 前端收到成功响应后清空密码，建立 `identity` 状态并将 `signed` 设为 true。Vue 随后渲染主页布局，`busy` 在登录函数返回后恢复 false。
6. 前端立即开始 `GET /api/catalog`，但不等待它完成。因此主页外框可以先显示，书架内容在目录请求完成后再出现。首次加载仍可能表现为书架短暂为空，因为页面目前没有单独的书目加载状态占位。

### 登录耗时的主要同步步骤

登录页面必须等待 `/api/login` 返回后才能切换到主页。因而本地密码的 PBKDF2 校验、首次密码写入和 LDAP 远程认证时间都会计入“点击登录到主页外框显示”的时间。PBKDF2 的高迭代数是有意的密码防护成本。当前 API middleware 在请求处理期间持有服务状态锁，登录计算期间其他 API 请求也可能等待该锁。

## 四、主页目录请求 `/api/catalog`

认证成功后，`loadCatalog()` 只发一个 catalog 请求。后端会装配完整目录数据，而不是只返回主页首屏的最近书籍。

### 后端检查和查询

1. middleware 从 Cookie 找到 Session，确认会话未过期，并确定 admin 或 reader 权限。
2. 检查后台任务列表，计算 `scanning` 标志。queued 或 running 扫描都会令此值为 true。
3. 查询所有当前会话可见的活动书籍。管理员可看到全部书库，普通读者只看到未停用且获授权书库中的书籍。
4. 每本书的 metadata JSON 被解码为书名、作者、出版社、主题、描述、语言、编号、日期、路径、格式、添加时间和页数等字段。查询还计算收藏该书的不同读者数量。
5. 查询当前读者的收藏清单、收藏书籍 ID 和收藏时间。未初始化过读者数据的账户会得到空的“我的收藏”清单。
6. 查询当前读者的阅读位置、最近打开时间、阅读时长和进度。逐条检查书籍是否仍可访问，只返回当前可访问的记录。
7. 复制当前会话可见的书库列表及内存中的目录路径。普通读者看不到书库服务器绝对路径。
8. JSON 响应包含 `libraries`、`books`、`directories`、`reading`、`lists`、`favoriteDates`、`scanning` 和 `booksPerPage`。

### 前端收到 catalog 后的处理

1. `catalog` ref 被整个替换为响应对象，缺失的书库列表补为空数组。
2. `imageVersion` 加一，使封面 URL 的 `?v=` 更新，浏览器重新请求可见封面。封面 `<img>` 使用 lazy loading，并发出独立的 `/api/book/{id}/cover` 请求。没有封面时接口可能返回 404，组件会隐藏损坏/缺失的封面图并显示封面底色。
3. 如果 `scanning=true`，设置 3 秒定时器再次加载整个 catalog。直到扫描结束，每轮都会重复书籍列表、读者收藏/阅读记录及书库目录数据传输和前端解码。
4. `BookshelfView` 使用当前 catalog 在客户端生成主页内容。最近阅读按 `reading.Opened` 排序，最多展示 10 本。最近新增按 `Added` 排序，最多展示 10 本。书架组件会在客户端对全部可见书籍做排序和分组计算，然后切片显示首页需要的书籍。

## 五、数据量与可能的性能热点

- 登录 API 本身会进行 600,000 轮 PBKDF2。真实耗时取决于服务器 CPU；LDAP 登录还包含目录服务网络延迟。
- `/api/catalog` 返回全部可见书籍 metadata，即使主页只显示最近阅读和最近新增各 10 本。书量越大，SQLite 读取、JSON 编码、网络传输、浏览器 JSON 解码和 Vue 响应式更新成本越高。
- catalog 的书籍 SELECT 为每本书计算收藏人数。当前查询中收藏人数使用相关子查询，书籍数量和收藏记录增大时需要关注数据库查询耗时。
- catalog 在 `scanning=true` 时每 3 秒全量重复请求。长时间扫描和大书库会叠加数据库、带宽和浏览器处理开销。
- 每次 catalog 响应都会递增 `imageVersion`。封面 `<img>` 同时把它作为 Vue `key` 和 URL 查询参数，所以扫描轮询时现有封面节点也会重建并重新请求。即使浏览器缓存命中，仍会有 DOM 更新和资源请求检查成本。
- 封面与 catalog 分开按图片请求。首页浏览器通常只立即加载视口附近封面，但滚动时会继续发出封面请求。
- 后端每个 API 请求会记录 `duration` 和 `lock_wait`。可以按同一请求日志查看 `/api/login` 与 `/api/catalog` 的耗时。登录慢但 catalog 快，优先看认证与 PBKDF2/LDAP。登录快但主页填充慢，优先看 catalog 查询、响应体大小和浏览器解码。

## 六、建议的逐段诊断方法

1. 浏览器开发者工具 Network 中检查 `/api/session`、`/api/login`、`/api/catalog` 的 Timing、响应体大小和状态码。
2. 后端日志用 `request_id` 对应 API 请求，比较 `duration` 与 `lock_wait`。`/api/login` 识别认证成本，`/api/catalog` 识别主页数据装载成本。
3. 查看 `/api/catalog` 的 `books` 数量、各条 metadata 大小、收藏清单数量和目录树长度，判断当前是 SQL、JSON 响应还是浏览器渲染占主导。
4. 如果 `scanning=true`，再检查后台任务日志中的扫描阶段和进度。扫描不会在普通系统启动时自动开始。

本文说明当前实现的行为，不代表已经对每个部署环境进行计时。不同 CPU、书库规模、SQLite 数据量、网络和浏览器会造成明显差异。
