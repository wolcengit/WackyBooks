# WackyBooks 数据库表结构

项目使用 SQLite。数据库默认位于 `data/state.sqlite`，设置 `WACKY_DATA` 可指定数据目录。当前结构版本为 `PRAGMA user_version = 12`，包含 22 张业务表。应用打开连接时启用外键检查和 WAL，并设置 5000 毫秒的繁忙等待时间。建表定义与迁移入口见 [storage_sqlite.go](../internal/server/storage_sqlite.go)、[audio_scan.go](../internal/server/audio_scan.go) 和 [metadata_changes.go](../internal/server/metadata_changes.go)。

## 表关系

```mermaid
erDiagram
    readers ||--o| users : "共享主键"
    users ||--o{ grants : "拥有授权"
    libraries ||--o{ grants : "授予访问权限"
    libraries o|--o{ books : "收录"
    libraries ||--o{ audio_tracks : "收录音频"
    audio_tracks ||--o{ audio_playback : "播放进度"
    readers ||--o{ audio_playback : "续听"
    readers ||--o{ reading : "记录阅读"
    books ||--o{ book_renames : "保留书目修正"
    ai_jobs ||--o{ ai_suggestions : "生成建议"
    books ||--o{ metadata_change_items : "关联变更快照"
    metadata_changes ||--|{ metadata_change_items : "记录变更明细"
    metadata_changes ||--o{ metadata_aliases : "创建别名"
    books ||--o{ reading : "关联阅读记录"
    readers ||--o{ lists : "拥有收藏列表"
    lists ||--o{ favorites : "包含收藏条目"
    books ||--o{ favorites : "被收藏"
    readers ||--o{ tags : "拥有标签"
    readers ||--o{ opds_keys : "拥有设备密钥"
    tags ||--o{ book_tags : "包含标记条目"
    books ||--o{ book_tags : "被标记"
```

`settings` 独立保存全局配置。字段表中的「必填」表示记录落库后该列须有值，整数主键可由 SQLite 分配。「—」表示 DDL 未声明 `DEFAULT`，允许为空的列省略时取 `NULL`。各表的 `INTEGER PRIMARY KEY` 是 SQLite `rowid` 的别名。

## 持久化业务表

### `settings` 全局配置

| 字段 | 类型 | 必填 | 默认值 | 约束与用途 |
| --- | --- | --- | --- | --- |
| `id` | INTEGER | 是 | — | 主键，`CHECK(id=1)` 使表最多保留一行 |
| `password` | TEXT | 是 | — | 管理员密码凭据，初始为空字符串，表示尚未完成初始化设置 |
| `ldap` | TEXT | 是 | — | LDAP 配置 JSON，包含启用开关、服务器地址、绑定账户、搜索条件和 CA 等 |
| `oidc` | TEXT | 是 | — | OIDC 配置 JSON，包含签发方、客户端、回调地址、作用域和管理员声明映射等 |
| `books_per_page` | INTEGER | 是 | `10` | 每页展示的书籍数量配置，应用读取非正值时回退到 10 |

首次建库时应用写入 `id=1` 的初始配置。LDAP 和 OIDC 字段分别序列化自 [LDAPConfig](../internal/server/ldap_config.go) 和 [OIDCConfig](../internal/server/handler_oidc.go)。旧版 LDAP 地址与过滤器在读取时转换，下一次保存设置时写入新格式。

### `libraries` 书库配置

| 字段 | 类型 | 必填 | 默认值 | 约束与用途 |
| --- | --- | --- | --- | --- |
| `id` | INTEGER | 是 | — | 主键 |
| `public_key` | TEXT | 是 | — | 唯一，由应用生成的书库标识 |
| `name` | TEXT | 是 | — | 书库显示名称 |
| `directory` | TEXT | 是 | — | 扫描目录的绝对路径 |
| `formats` | TEXT | 是 | `''` | 逗号分隔的格式，空值沿用旧格式范围，不含音频 |
| `kind` | TEXT | 是 | `mixed` | 综合库、图书库、音乐库、有声书库、视频库分别为 mixed、books、music、audiobook、video |
| `sequence` | INTEGER | 是 | — | 书库排序值，应用按升序加载 |

### 音频索引与播放

- `audio_tracks`：自增主键 `id`，`(library_id,path)` 唯一。`stamp` 判断变动，`active` 标识在线状态，`modified` 为源文件修改时间（毫秒）。分类、标题、曲号、分卷、自然排序键与搜索文本随扫描更新。`cover` 是相对路径，`artwork` 是缩略图缓存键。删除书库级联删除曲目。
- `audio_playback`：主键 `(reader_id,track_id)`，`position` 和 `duration` 以秒保存小数，`updated` 为 Unix 毫秒。曲目离线保留进度，删除曲目级联删除进度。
- `audio_covers`：文本主键 `hash` 和 JPEG 二进制 `jpeg`；独立缓存，共享封面可复用。服务关闭后可清空表内缓存，后续按请求重建。

### `readers` 读者身份

| 字段 | 类型 | 必填 | 默认值 | 约束与用途 |
| --- | --- | --- | --- | --- |
| `id` | INTEGER | 是 | — | 主键，供用户、阅读记录、收藏列表和标签引用 |
| `public_key` | TEXT | 是 | — | 唯一，应用通过此标识查找读者 |
| `initialized` | INTEGER | 是 | `0` | 读者数据初始化标记，应用以 `1` 表示已完成 |

### `opds_keys` OPDS 设备密钥

`id` 为自增主键，`reader_id` 关联读者。`name` 为同一读者下唯一的设备名称，`created_ms` 记录创建时间。`digest` 仅存储随机密钥的 SHA-256 摘要并设唯一索引。撤销时按读者和密钥 ID 删除记录。

### `users` 用户账号

| 字段 | 类型 | 必填 | 默认值 | 约束与用途 |
| --- | --- | --- | --- | --- |
| `id` | INTEGER | 是 | — | 主键兼外键，引用 `readers.id` |
| `username` | TEXT | 是 | — | 用户名，列上无数据库唯一约束 |
| `source` | TEXT | 是 | — | 账号来源，应用使用 `local`、`ldap`、`oidc` |
| `password_hash` | TEXT | 是 | — | 本地账号密码哈希，外部认证账号可存空字符串 |
| `disabled` | INTEGER | 是 | — | 停用标记，应用按布尔值读写 |

### `books` 书目索引

| 字段 | 类型 | 必填 | 默认值 | 约束与用途 |
| --- | --- | --- | --- | --- |
| `id` | INTEGER | 是 | — | 主键，供阅读、收藏和标签记录引用 |
| `public_key` | TEXT | 是 | — | 唯一，扫描时用于查找并更新已有书目 |
| `library_id` | INTEGER | 否 | — | 外键，引用 `libraries.id`，删除书库时置为 `NULL` |
| `metadata` | TEXT | 是 | `'{}'` | 书目 JSON，包括标题、作者、出版方、丛书、主题、简介、语言、标识符、日期，以及文件路径、格式、加入时间和页数 |
| `search_text` | TEXT | 是 | `''` | 应用将书目检索字段拼接并转为小写，关键词查询使用 `instr` |
| `title` | TEXT | 是 | `''` | 小写标题，用于书目查询排序 |
| `format` | TEXT | 是 | `''` | 书籍文件格式 |
| `active` | INTEGER | 是 | `0` | 扫描状态，`1` 表示本次扫描命中，`0` 表示离线 |

扫描在事务中先将处理范围内的书目标为离线，再用扫描结果更新或插入书目。未命中的书目保留原有 ID，阅读、收藏和标签记录可继续引用。写入和查询见 [handler_catalog.go](../internal/server/handler_catalog.go)。

### `book_renames` 书目名称修正

| 字段 | 类型 | 必填 | 默认值 | 约束与用途 |
| --- | --- | --- | --- | --- |
| `book_id` | INTEGER | 是 | — | 引用 `books.id`，删除书籍记录时级联删除 |
| `kind` | TEXT | 是 | — | `publishers`、`authors` 或 `series` |
| `original` | TEXT | 是 | — | 原始名称，与书籍 ID、分类组成联合主键 |
| `name` | TEXT | 是 | — | 编辑后的名称，扫描时按原始值逐一应用 |

### AI 分析与书目变更

| 表 | 关键字段与用途 |
| --- | --- |
| `ai_config` | 单行 `id=1`，`config` 为配置 JSON。未配置时无记录。模型密钥可由服务读取，数据库和备份需限制访问。 |
| `ai_jobs` | `kind`、`scope`、`selection`、`model` 保存任务范围和模型；`status`、`cursor`、`total`、`done`、`calls`、`tokens`、`error` 和 `created` 保存状态、进度、用量和创建时间。 |
| `ai_suggestions` | 每个 `(kind,source)` 至多一条最新结果，`job_id` 关联任务。`target`、`reason`、`confidence`、`count` 为建议和作品数；`evidence` 核验关联版本和字段，`fingerprint` 用于增量缓存，`status` 区分待审、忽略、无需变更和已接受。 |
| `metadata_changes` | `kind`、`names`（原名到目标名的 JSON 映射）、`actor`、`origin`、`count`、`created` 和 `undone`，按整笔操作记录。时间为 Unix 毫秒，未撤销时 `undone=0`。 |
| `metadata_change_items` | 联合主键 `(change_id,book_id)`，关联变更与书籍。`before_value`、`after_value` 记录单个分类字段，作者按 JSON 数组存储；`mappings` 记录操作前该分类的书目修正。 |
| `metadata_aliases` | `(kind,source)` 唯一，`target` 为已确认的目标，`change_id` 指向首次建立规则的变更。仅用于生成建议，不等同于按文件生效的 `book_renames`。 |

### `grants` 书库授权

| 字段 | 类型 | 必填 | 默认值 | 约束与用途 |
| --- | --- | --- | --- | --- |
| `id` | INTEGER | 是 | — | 主键 |
| `reader_id` | INTEGER | 是 | — | 外键，引用 `users.id`，删除用户时级联删除 |
| `library_id` | INTEGER | 是 | — | 外键，引用 `libraries.id`，删除书库时级联删除 |

`UNIQUE(reader_id, library_id)` 使同一用户对同一书库最多有一条授权。

### `reading` 阅读记录

| 字段 | 类型 | 必填 | 默认值 | 约束与用途 |
| --- | --- | --- | --- | --- |
| `id` | INTEGER | 是 | — | 主键 |
| `reader_id` | INTEGER | 是 | — | 外键，引用 `readers.id` |
| `book_id` | INTEGER | 是 | — | 外键，引用 `books.id` |
| `position` | INTEGER | 是 | — | 阅读器上报的整数位置 |
| `opened_ms` | INTEGER | 是 | — | 最近打开时间，Unix 毫秒时间戳 |
| `duration_ms` | INTEGER | 是 | `0` | 累计阅读时长，单位为毫秒 |
| `progress` | INTEGER | 否 | — | 阅读进度百分比，API 接受 0–100，`NULL` 表示尚无进度值 |

`UNIQUE(reader_id, book_id)` 使每位读者对每本书只有一条阅读记录。更新时保留较大的打开时间，未上报进度时保留已有进度。读写见 [handler_reading.go](../internal/server/handler_reading.go)。

### `lists` 收藏列表

| 字段 | 类型 | 必填 | 默认值 | 约束与用途 |
| --- | --- | --- | --- | --- |
| `id` | INTEGER | 是 | — | 主键 |
| `reader_id` | INTEGER | 是 | — | 外键，引用 `readers.id` |
| `name` | TEXT | 是 | — | 收藏列表名称 |

`UNIQUE(reader_id, name)` 限制同一读者的列表名称唯一。

### `favorites` 收藏条目

| 字段 | 类型 | 必填 | 默认值 | 约束与用途 |
| --- | --- | --- | --- | --- |
| `id` | INTEGER | 是 | — | 主键 |
| `list_id` | INTEGER | 是 | — | 外键，引用 `lists.id`，删除列表时级联删除 |
| `book_id` | INTEGER | 是 | — | 外键，引用 `books.id` |
| `added_ms` | INTEGER | 否 | — | 加入收藏的时间，存在时以 Unix 毫秒时间戳存储 |
| `sequence` | INTEGER | 是 | — | 列表内排序值，新收藏在现有最大值后追加，空列表从 0 开始 |

`UNIQUE(list_id, book_id)` 限制同一列表内的书籍唯一。

### `tags` 读者标签

| 字段 | 类型 | 必填 | 默认值 | 约束与用途 |
| --- | --- | --- | --- | --- |
| `id` | INTEGER | 是 | — | 主键，带 `AUTOINCREMENT` |
| `reader_id` | INTEGER | 是 | — | 外键，引用 `readers.id` |
| `name` | TEXT | 是 | — | 标签名称 |

`UNIQUE(reader_id, name)` 限制同一读者的标签名称唯一。

### `book_tags` 书籍标签关联

| 字段 | 类型 | 必填 | 默认值 | 约束与用途 |
| --- | --- | --- | --- | --- |
| `tag_id` | INTEGER | 是 | — | 联合主键第 1 列，外键引用 `tags.id`，删除标签时级联删除 |
| `book_id` | INTEGER | 是 | — | 联合主键第 2 列，外键引用 `books.id` |

`PRIMARY KEY(tag_id, book_id)` 保证同一标签对同一本书只关联一次。标签归属通过 `tags.reader_id` 确定，业务读写见 [handler_tags.go](../internal/server/handler_tags.go)。

## 索引与外键行为

| 显式索引 | 所属表 | 列顺序 | 用途 |
| --- | --- | --- | --- |
| `books_library` | `books` | `(library_id, active)` | 按书库和上线状态筛选书目 |
| `favorites_book` | `favorites` | `(book_id, list_id)` | 从书籍查找收藏条目 |
| `ai_queue` | `ai_jobs` | `(status, id)` | 按入队顺序取任务 |
| `ai_review` | `ai_suggestions` | `(status, kind, id)` | 按状态和分类查询建议 |
| `changes_by_book` | `metadata_change_items` | `(book_id, change_id)` | 撤销时检查后续变更 |

SQLite 为各 `UNIQUE` 约束及 `book_tags` 的联合主键建立隐式唯一索引。所有业务外键的更新动作默认为 `NO ACTION`，上述字段表中未标注删除动作的外键，其删除动作也为 `NO ACTION`。删除用户会删除其授权，关联的读者身份及以读者为主体的记录仍保留。

## 临时表与 SQLite 内部表

| 表 | 字段与约束 | 用途 |
| --- | --- | --- |
| `desired_users` | `id INTEGER PRIMARY KEY` | 保存设置时暂存目标用户 ID |
| `desired_grants` | `reader_id INTEGER`、`library_id INTEGER`，两列允许为 `NULL`，`UNIQUE(reader_id, library_id)` | 保存设置时暂存目标书库授权，通过实际书库 ID 填充 |
| `sqlite_sequence` | `name`、`seq`，均未声明列类型 | SQLite 自动维护的内部表，记录 `tags`、`opds_keys`、`ai_suggestions` 和 `metadata_aliases` 的自增序列 |

两个临时表由 `writeSettings` 创建，用于同步用户和授权，并在同一事务内显式删除。

## 结构迁移

| 启动时版本 | 处理方式 |
| --- | --- |
| `0` | 创建完整业务结构，写入初始全局配置，标记为版本 `12` |
| `4` | 为 `settings` 增加 `books_per_page`，默认值为 `10`，随后执行版本 `5` 的步骤 |
| `5` | 将当时允许格式列表以外的在线书目置为离线，所用列表排除 `md`，随后执行版本 `6` 的步骤 |
| `6` | 若 `libraries.formats` 尚不存在，则添加该列，随后执行版本 `7` 的步骤 |
| `7` | 创建 `tags`、`book_tags`，随后执行版本 `8` 的步骤 |
| `8` | 创建 `opds_keys`，随后执行版本 `9` 的步骤 |
| `9` | 创建 `book_renames`，随后执行版本 `10` 的步骤 |
| `10` | 新增 AI 分析与书目变更的六张表及索引，将版本设为 `11`，不回填旧变更 |
| `11` | 新增书库类型、音频索引、播放进度、封面缓存及相关索引，保留旧格式配置，升级为 `12` |
| `12` | 使用现有结构 |
| 其他 | 启动时返回不支持的数据库版本错误 |

版本 `4` 到 `11` 的升级步骤在启动时按顺序于同一事务内执行。实现见 [initializeStorage](../internal/server/storage_sqlite.go)。
