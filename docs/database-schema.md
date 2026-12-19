# 数据库结构

[返回项目首页](../README.md) · [备份与恢复](deployment.md#备份升级与恢复) · [贡献指南](../CONTRIBUTING.md)

SQLite 文件位于 `WACKY_DATA` 目录下的 `state.sqlite`。当前结构版本为 `PRAGMA user_version = 23`，共 30 张业务表。服务启用外键检查和 WAL，繁忙等待时间为 5 秒。原始媒体文件不存入数据库。

## 表关系

```mermaid
erDiagram
    readers ||--o| users : "共享主键"
    users ||--o{ grants : "拥有授权"
    libraries ||--o{ grants : "授予访问权限"
    libraries ||--o| library_directories : "保存目录列表"
    libraries o|--o{ books : "收录"
    libraries ||--o{ audio_tracks : "收录音频"
    audio_tracks ||--o{ audio_playback : "播放进度"
    readers ||--o{ audio_playback : "续听"
    lists ||--o{ audio_favorites : "收藏音轨"
    audio_tracks ||--o{ audio_favorites : "被收藏"
    tags ||--o{ audio_tags : "标记音轨"
    audio_tracks ||--o{ audio_tags : "被标记"
    readers ||--o{ annotations : "记录书签和笔记"
    books ||--o{ annotations : "定位文件"
    readers ||--o{ progress_history : "保留历史位置"
    readers ||--o{ progress_devices : "标识最近写入端"
    readers ||--o{ offline_time : "离线时长去重"
    books ||--o{ offline_time : "累计阅读时长"
    readers ||--o{ reading_receipts : "计时去重"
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

图中展示外键关系。全局配置 `settings`、模型配置 `ai_config` 和封面缓存 `audio_covers` 独立存储。

## 数据与生命周期

下表按业务说明数据归属。字段、约束和索引以[核心表定义](../internal/server/storage_sqlite.go)、[音频表定义](../internal/server/audio_scan.go)和[书目治理表定义](../internal/server/metadata_changes.go)为准。

| 模块 | 表 | 说明 |
| --- | --- | --- |
| 系统设置 | `settings` | 单行配置，包含管理员密码哈希、LDAP、OIDC、每页书籍数量（`books_per_page`）和其他显示数量（`page_sizes` JSON）。网页会话仅保存在内存中。 |
| 账号与身份 | `readers`、`users` | 共享整数主键。阅读数据归属读者身份；用户记录保存登录来源、用户名、角色、密码哈希和停用状态。内置管理员有读者身份，无普通用户记录。 |
| 授权与设备 | `grants`、`opds_keys` | 用户和书库的授权组合唯一。设备密钥关联读者，使用 SHA-256 摘要认证。新建或补录的密钥另存 AES-256-GCM 密文，供本人再次复制。 |
| 书库 | `libraries` | 保存稳定标识、名称、绝对路径、类型、格式及排序。删除书库会级联删除对应授权和音轨。 |
| 目录 | `library_directories` | 每个书库保存一份相对目录列表，包含空目录。扫描或可用性检查成功时与文件索引一起提交，删除书库时级联清理。 |
| 书目与视频 | `books` | 每个文件对应一条索引，含元数据、检索文本、格式和在线状态。移除书库时 `library_id` 置空，离线记录可保留关联数据。 |
| 阅读扩展 | `annotations`、`progress_devices`、`offline_time` | 启动时在 v23 上幂等创建。书签和笔记按读者、文件及标注 ID 隔离，保留内容版本。设备标识与最后一次进度写入匹配。离线时长按阅读会话保存已确认的累计毫秒数，重复上传仅计增量。 |
| 进度历史 | `progress_history` | 在 v23 上幂等创建，按读者、资源类型、资源编号及版本保存位置快照。保留最近 20 个版本范围，查询时过滤旧文件版本。删除图书或音轨时触发器同步清理对应的历史和 `progress_devices` 来源记录。 |
| 进度同步 | `reading_receipts` | 按读者和请求标识对阅读心跳去重，后续心跳清理一小时前的回执。两张进度表均增加 `revision`、`mutation` 和 `content_version`，图书另有 `locator` 保存版本化 JSON 定位信息。 |
| 阅读与观看 | `reading` | 每位读者对每个文件有一条记录。`position` 随阅读器表示页、章节、滚动位置、CSV 数据行偏移量或视频秒数；`opened_ms` 和 `duration_ms` 分别为最近打开时间和累计时长，单位均为毫秒。 |
| 收藏与标签 | `lists`、`favorites`、`tags`、`book_tags` | 清单与标签归属读者。清单内和标签内分别按书籍去重；收藏人数按读者去重。 |
| 音频收藏与标签 | `audio_favorites`、`audio_tags` | 与书籍共用个人清单和标签，按音轨去重。音轨下架时保留关联，删除音轨、清单或标签时级联清理对应关联。见[音频关联表定义](../internal/server/audio_collections.go)。 |
| 音频 | `audio_tracks`、`audio_playback`、`audio_covers` | 音轨按书库和相对路径唯一。CUE 分轨使用含曲号的虚拟路径，`source` 指向源文件，`cue_start` 和 `seconds` 分别记录起点和时长，单位为秒。进度按读者和音轨保存，位置与时长以秒计，更新时间以毫秒计。离线时保留进度，删除音轨时级联删除进度。JPEG 缩略图按哈希缓存。 |
| 分类修正 | `book_renames` | 按文件、分类和原名保存目标名称，重扫时对匹配的原值重新应用。 |
| 模型分析 | `ai_config`、`ai_jobs`、`ai_suggestions` | 保存服务配置、任务检查点、用量和建议。删除任务时清空任务内容，保留任务 ID 和 `deleted` 状态，以维持建议的外键关联。每个分类的每个原名最多保留一条最新结果；指纹用于增量分析。 |
| 历史与别名 | `metadata_changes`、`metadata_change_items`、`metadata_aliases` | 整笔变更关联逐书字段快照与历史映射，用于撤销。删除历史只更新 `deleted` 标记，保留快照和撤销状态。别名只生成待审建议，区别于已应用的分类修正。 |

## 查询与扫描

- 启动时从 SQLite 恢复在线书目索引和目录树，不读取所有原始文件。首页只请求摘要，目录与分类按需分页，封面另行加载。详见[书目查询](../internal/server/handler_catalog.go)。
- 视频使用书目索引和阅读记录，通过 `videos_title_v4` 和 `reading_recent` 等索引查询。音频不进入内存书架，按书库授权从独立音轨表分页查询，见[音频接口](../internal/server/handler_audio.go)。
- 扫描按书库更新在线状态。书目按稳定标识匹配原记录；音频根据文件及附属文件的变化决定是否重读标签。

## 结构迁移

| 启动时版本 | 处理方式 |
| --- | --- |
| `0` | 创建完整业务结构，写入初始全局配置，标记为版本 `23` |
| `4` | 为 `settings` 增加 `books_per_page`，默认值为 `10`，随后执行版本 `5` 的步骤 |
| `5` | 将当时允许格式列表以外的在线书目置为离线，所用列表排除 `md`，随后执行版本 `6` 的步骤 |
| `6` | 若 `libraries.formats` 尚不存在，则添加该列，随后执行版本 `7` 的步骤 |
| `7` | 创建 `tags`、`book_tags`，随后执行版本 `8` 的步骤 |
| `8` | 创建 `opds_keys`，随后执行版本 `9` 的步骤 |
| `9` | 创建 `book_renames`，随后执行版本 `10` 的步骤 |
| `10` | 新增 AI 分析与书目变更的六张表及索引，将版本设为 `11`，不回填旧变更 |
| `11` | 新增书库类型、音频索引、播放进度、封面缓存及相关索引，保留旧格式配置，升级为 `12` |
| `12` | 创建 `audio_favorites`、`audio_tags` 及音轨索引，升级为 `13` |
| `13` | 新增 `users.role`，本地账号默认普通用户，外部账号保留登录源映射，升级为 `14` |
| `14` | 未指定角色的账号转为普通用户，保留手动角色和书库授权，升级为 `15` |
| `15` | 为 `opds_keys` 添加可空的 `sealed_secret` 列，保留已有摘要，升级为 `16` |
| `16` | 新增 `metadata_changes.deleted` 标记，已有记录默认为未删除，升级为 `17` |
| `17` | 新增 `settings.page_sizes`，保留已有封面列表设置，按原每页 50 行把 CSV 页码转为数据行偏移量，升级为 `18` |
| `18` | 为音轨增加 `codec` 和 `seconds`，随后执行版本 `19` 的步骤 |
| `19` | 为音轨增加 `source` 和 `cue_start`，升级为 `20` |
| `20` | 移除已停用的音频库和曲目，清理对应授权、进度、收藏和标签关联，升级为 `21` |
| `21` | 创建 `library_directories`，升级为 `22`。首次重扫前通过书目和音轨恢复已有目录 |
| `22` | 为阅读与音频位置增加版本、请求标识与内容标识，新增阅读定位和计时回执，已有记录初始化为版本 1 |
| `23` | 使用现有结构 |
| 其他 | 启动时返回不支持的数据库版本错误 |

从版本 `4` 至 `22` 启动时，后续迁移按顺序在同一事务内完成，直至版本 `23`。实现见 [initializeStorage](../internal/server/storage_sqlite.go)。
