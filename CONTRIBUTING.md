# 参与贡献

感谢你参与 WackyBooks。提交贡献即表示同意按项目的 [MIT 许可证](LICENSE) 发布该贡献。请遵守[行为准则](CODE_OF_CONDUCT.md)。

## 反馈问题

在 [GitHub Issues](https://github.com/wolcengit/WackyBooks/issues) 搜索已有讨论。报告问题时请附上提交号或版本、部署方式、系统和浏览器版本、复现步骤、预期及实际结果。涉及扫描或播放时，请注明文件格式、大小和书库规模。日志请先脱敏。

安全问题请按[安全政策](SECURITY.md)私下报告。

## 本地开发

从 `main` 创建主题分支。后端需要 Go 1.25 或更新版本；修改前端时另需 Node.js 22.12 或更新版本和 npm。以下各段命令均从仓库根目录执行。

| 目录 | 用途 |
| --- | --- |
| [cmd/wackybooks](cmd/wackybooks/) | 服务入口、环境变量和日志初始化 |
| [internal/server](internal/server/) | HTTP 接口、认证、扫描、SQLite 存储及测试 |
| [frontend/src](frontend/src/) | Vue 页面、组件和共享逻辑 |
| [frontend/readers](frontend/readers/) | 独立打包的浏览器阅读器 |
| [internal/webui](internal/webui/) | 静态资源服务及内嵌生产资源 |
| [docs](docs/) | 使用指南与[数据库结构](docs/database-schema.md) |

### 后端

```bash
go run ./cmd/wackybooks
```

打开 `http://127.0.0.1:8080`。服务使用仓库中的内嵌资源，单独开发后端无需构建前端。请使用测试书库和独立的数据目录，运行配置见[部署指南](docs/deployment.md#环境变量)。

### 前端

保持 Go 服务运行，在另一个终端执行：

```bash
cd frontend
npm ci
npm run dev
```

打开 Vite 输出的地址（通常为 `http://127.0.0.1:5173`）。开发服务器将 `/api` 和 `/vendor` 代理到 `http://127.0.0.1:8080`，可通过 `WACKY_FRONTEND_BACKEND` 修改目标。测试 OPDS 时直接使用 Go 服务地址。

### 更新内嵌资源

Vue 应用与阅读器使用独立的依赖锁文件。只需构建有改动的部分：

```bash
# Vue 应用
npm --prefix frontend ci
npm --prefix frontend run build
```

```bash
# 浏览器阅读器
npm --prefix frontend/readers ci
npm --prefix frontend/readers run build
```

Go 和 Docker 构建都会直接嵌入 `internal/webui/dist/`。构建后重新启动 Go 服务验证页面。提交源码时一并提交更新后的入口、入口引用的资源或对应阅读器产物。请保留 `vendor/` 中的资源和许可证，避免提交本地构建遗留的无关文件。

## Android 与跨端回归

Android 独立构建步骤见 [Android 使用说明](docs/android.md)。在已安装 Python Playwright 与 Chromium 的环境中，从仓库根目录执行 `python3 frontend/tests/progress.py`。脚本编译测试服务，使用临时目录、随机端口及独立登录会话，覆盖桌面与移动视口、PDF 并发冲突、TXT 定位、断网恢复和音频进度。

## 提交前检查

用 `gofmt` 格式化改动的 Go 文件，为行为变化补充测试。运行与改动相关的检查：

```bash
go test ./...
go vet ./...
git diff --check
```

本机可执行文件的构建步骤见[直接运行](docs/deployment.md#直接运行)。也可通过 Docker Buildx 导出 Linux 可执行文件 `dist/wackybooks`：

```bash
docker buildx build --target binary --output type=local,dest=dist .
```

向 `main` 提交 Pull Request，说明问题、改动和验证方式。界面变更请附截图；涉及配置、数据迁移或用户操作时同步更新文档。不要提交本地数据库、凭据、个人配置、可执行文件或打包归档。
