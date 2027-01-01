# AxiomDAM

[English](README.md) | 简体中文

一款可自行托管的创作者素材库。原始文件保存在官方 Perkeep 内容寻址存储中；标题、标签、自定义字段、素材集、版本和分享信息保存在 Postgres 中。

## 0.1 版本功能

- 流式上传、SHA-256 内容去重，以及 Perkeep 分块存储。
- 支持断点恢复的本地目录导入；只读扫描并持久记录 checkpoint。
- 自适应网格和列表视图、收藏、素材集、标签、自定义字段和批量操作。
- 支持搜索标题、文件名、描述和标签，并可按文件类型、标签、素材集和日期筛选。
- 支持自定义字段精确筛选，并按常用字段和值聚合展示 facets。
- 为 JPEG、PNG、GIF 和 WebP 自动校正 EXIF 方向并生成缩略图；另支持有界的 PDF 首页与 SVG 子集缩略图；可播放浏览器支持的视频和音频格式。
- 不可变的版本历史、支持 HTTP Range 的原件下载，以及版本恢复。
- 有向的 `derived_from` 和 `used_in` 素材关系，支持正反向浏览，并阻止导出来源形成循环。
- 可设置过期时间、随时撤销，并固定到特定版本和标题的分享链接。
- 可恢复的回收站；素材移入回收站时，会永久撤销已有分享链接。
- 真实磁盘容量告警，以及默认仅预演、需显式指定回收站保留期的离线垃圾回收。
- 私有所有者登录、HttpOnly 会话、CSRF 防护、上传大小限制、请求限流和元数据导出。

Server/Web 产品定位为**单所有者、单实例**服务，不包含协作、后台文件夹监视、AI 分析、云盘导入、Adobe 插件、S3 存储或图数据库。桌面端使用独立的本地素材库，提供本地文件夹工作区和可选的 S3 兼容同步；不会连接或同步 Server catalog。应用直接嵌入 Perkeep 官方存储库，无需单独运行 Perkeep 服务。Postgres 是 Server 的素材元数据和搜索权威数据源。不支持预览的格式仍可作为原件保存和下载，不会伪造预览。

## 快速开始

需要 Docker Compose v2 和 GNU Make。容器工作流会在 Docker 中构建前后端镜像，无需在主机上安装 Node.js。

```sh
make docker-images
make init
docker compose up -d --wait
```

`make init` 会先构建镜像，再以当前宿主机用户运行初始化程序，创建权限受限且归当前用户所有的 `.env`。如只需打包镜像，可运行 `make docker-images VERSION=0.2.0`。

### 使用已发布的 GHCR 镜像

从 [GitHub Releases](https://github.com/zhuyanxi/AxiomDAM/releases) 下载并解压对应系统的 `axiomdam_0.2.0_<os>_<arch>.tar.gz`。在解压目录中生成私有凭据，然后直接启动已发布的容器，无需本地构建：

```sh
./axiomdam init
AXIOMDAM_VERSION=v0.2.0 \
AXIOMDAM_BACKEND_IMAGE=ghcr.io/zhuyanxi/axiomdam-api \
AXIOMDAM_FRONTEND_IMAGE=ghcr.io/zhuyanxi/axiomdam-web \
docker compose up -d --wait
```

本机尚无镜像时，Compose 会自动拉取。匿名拉取要求两个 GHCR 包都为 **Public**。首次发布后，请检查两个包的页面；如有包仍为 Private，在包设置中将其可见性改为 Public。该操作不可撤销。在包公开前，需使用具有 `read:packages` 权限的令牌登录 GHCR。

## 桌面 GUI

基于 MyGo v1.0.0-beta.6 的桌面应用使用 MyGo 的**原生 UI（native UI）模式**：窗口由 MyGo 用 Go 绘制，不使用 webview，也没有前端构建。应用将 SQLite 素材目录和 Perkeep 原件保存在本机；不使用 HTTP API 服务或 PostgreSQL。可把本地文件夹绑定为**工作区（Workspace）**：后台监视器自动导入新文件，并把文件修改保存为新版本。可选 S3 兼容同步支持 AWS S3、R2、B2 和 MinIO endpoint，通过标准 AWS 凭证链授权，并在检测到并发修改时停止覆盖。桌面端还会生成有界的 PDF 首页和 SVG 子集缩略图。构建步骤、endpoint 配置、S3 权限和冲突处理见[桌面端说明](desktop/README.md)。桌面分享链接属于 Web 部署功能；需要其他设备访问时请使用服务器部署版。

## 界面截图

| 素材库 | 版本历史 |
| --- | --- |
| ![AxiomDAM 桌面素材库](docs/images/library-grid.png) | ![不可变素材版本历史](docs/images/asset-versions.png) |

| 素材来源关系 | 本地工作区监视 |
| --- | --- |
| ![有向素材来源关系](docs/images/asset-provenance.png) | ![桌面工作区监视本地文件夹](docs/images/workspaces.png) |

## 导入本地目录

服务启动后，可先扫描目录，再通过 API 导入文件：

```sh
make import SOURCE="$HOME/Creative Assets" IMPORT_STATE="$HOME/.local/state/axiomdam/creative-assets" IMPORT_ARGS=--dry-run
make import SOURCE="$HOME/Creative Assets" IMPORT_STATE="$HOME/.local/state/axiomdam/creative-assets"
```

源目录以只读方式挂载。checkpoint 必须保存在源目录之外且保持私有，并绑定源路径、API 地址、素材库和素材集。重复运行会跳过未变文件；由该导入创建且后续发生变化的文件会追加为新版本。如果文件最初只是去重命中了其他素材，之后变化会创建独立素材。删除源文件不会删除素材库中的资产。失败恢复和完整参数见 [API 文档](docs/API.md#local-folder-import)。

打开 `http://localhost:8080`。登录密钥保存在生成的 `.env` 文件中的 `AXIOMDAM_TOKEN` 字段内。该文件权限为 `0600`，已从 Git 和 Docker 构建上下文中排除，`init` 不会覆盖已有配置。请勿公开此文件。若需更换端口，初始化时使用 `make init PORT=8188 DB_PORT=54330`，无需本地 Go 二进制文件。

使用下载的发布版程序时，运行 `./axiomdam init`，然后执行 `docker compose up -d db --wait`，最后运行 `./axiomdam serve`。前端已经嵌入程序，无需安装 Node.js。请将生成的 `.env` 保留在工作目录中，或者通过环境变量提供配置。

## 开发与测试

可通过 API 导入本地目录。checkpoint 目录必须放在源目录之外；其中仅保存文件元数据与服务端素材 ID，不保存文件内容。

```sh
make dev-up
make import SOURCE="$HOME/Creative Assets" IMPORT_STATE="$HOME/.local/state/axiomdam/creative-assets" IMPORT_ARGS=--dry-run
make import SOURCE="$HOME/Creative Assets" IMPORT_STATE="$HOME/.local/state/axiomdam/creative-assets"
```

扫描器只读源目录、跳过符号链接、计算文件哈希、通过 API 去重，并从私有 checkpoint 恢复进度。文件变更时，只有该路径创建的素材才会追加新版本；若原文件只是去重命中了其他素材，则创建独立素材。详见 [API 文档](docs/API.md#local-folder-import) 的恢复与素材集选项。

删除源文件不会删除素材库中的资产。导入远端 HTTPS 服务时，设置 `IMPORT_API_URL=https://assets.example.com`。

```sh
docker compose up -d db --wait
./bin/axiomdam serve
```

Go 服务会提供生产版前端。开发前端时，Vite 可以将请求代理到 Go 服务，但出于安全考虑，浏览器写入操作要求请求来源与配置的站点地址一致。完整验证登录和写入流程时，请使用生产构建，并通过已配置的公开地址访问。

```sh
make test
AXIOMDAM_TEST_DATABASE_URL='postgres://axiomdam:YOUR_PASSWORD@localhost:54328/axiomdam?sslmode=disable' make test-integration
npm --prefix web exec playwright install chromium
npm --prefix web run test:e2e
make check
node scripts/backup-drill.mjs
```

Postgres 集成测试会创建独立的临时 schema，因此需要创建 schema 的权限。测试不会清空或截断现有素材库。浏览器测试会连接已配置运行的应用，导入带唯一名称的测试素材，并在结束时将测试素材移入回收站。若需要完全隔离的数据环境，请使用专用测试数据库。备份、恢复、HTTPS 部署和升级说明见[运维文档](docs/OPERATIONS.md)；HTTP 接口说明见 [API 文档](docs/API.md)。本地目录导入支持断点恢复且只读源文件；从源目录删除文件不会删除 DAM 素材。checkpoint 与重试语义见 [API 文档](docs/API.md#local-folder-import)。

运行浏览器验收测试前，先执行 `make dev-up`。测试浏览器会连接同源 Nginx 前端，再由它代理 `/api` 请求。原生后端开发仍可通过 `docker compose up -d db --wait` 和 `./bin/axiomdam serve` 使用内嵌前端。

可选的恢复演练需要本机 Compose 环境，并会短暂停止应用写入。演练会创建临时隔离项目，检查恢复后的元数据、素材关系、分享状态和原件 SHA-256，然后只删除演练自身创建的容器和数据卷。两个演练素材会保留在原素材库的回收站中。若不希望个人素材库出现测试数据，请在独立验收环境运行。

## 配置

| 变量 | 默认值或要求 |
| --- | --- |
| `AXIOMDAM_TOKEN` | 必填；至少 32 个字符。`init` 会生成含 256 位随机数据的密钥。 |
| `DATABASE_URL` | 原生运行模式必填；Compose 模式使用其私有 Postgres 服务。 |
| `AXIOMDAM_PUBLIC_URL` | 默认 `http://localhost:8080`；非本机地址必须使用 HTTPS。 |
| `AXIOMDAM_ADDR` | 默认 `127.0.0.1:8080`；Compose 容器内绑定到 `0.0.0.0:8080`。 |
| `AXIOMDAM_DATA_DIR` | 默认 `./data`；Compose 模式使用持久化的 `/data` 数据卷。 |
| `AXIOMDAM_MAX_UPLOAD_MB` | 默认 `512`；可配置为 1 到 2048。 |
| `AXIOMDAM_MIN_FREE_MB` | 默认 `1024`；另为两个并发上传的临时文件和 CAS 副本预留空间，可配置为 64 到 1048576。 |
| `AXIOMDAM_STORAGE_WARN_PERCENT` | 默认 `85`；磁盘使用率告警阈值，可配置为 50 到 99。 |
| `AXIOMDAM_PORT` | Compose 宿主机端口，默认 `8080`，仅绑定本机回环地址。 |
| `POSTGRES_PORT` | Compose 本地 Postgres 端口，默认 `54328`，仅绑定本机回环地址。 |
| `AXIOMDAM_VERSION` | Compose 镜像标签，默认 `0.2.0`。 |
| `AXIOMDAM_BACKEND_IMAGE` | 后端镜像名称，默认 `axiomdam-api`。 |
| `AXIOMDAM_FRONTEND_IMAGE` | 前端镜像名称，默认 `axiomdam-web`。 |
| `AXIOMDAM_TRUST_PROXY_HEADERS` | 默认 `false`；Compose 仅为内部 Nginx 到 API 的代理链路启用。 |

运行 `make docker-images` 会构建具有相同版本号的前后端镜像。Compose 直接运行这些镜像，不会隐式构建；`make dev-up` 会先构建镜像，再启动所有服务。只有 Nginx 前端和 Postgres 端口绑定到宿主机回环地址；API 仅能在 Compose 容器网络内访问。环境变量的优先级高于 `.env`。服务启动时会在事务中执行数据库迁移，并使用 advisory lock 避免并发迁移冲突。登录会话有效期为 12 小时，服务重启后会失效。请确保同一数据卷只运行一个应用实例。

## 发布

CI 会验证带 Postgres 的 Go 测试、前端生产构建、浏览器工作流和依赖漏洞。推送 `v*` 格式的标签会构建 Linux/macOS 服务端二进制、原生桌面端安装包（macOS/Windows/Linux）、校验和、第三方许可文件，并分别发布 `axiomdam-api` 和 `axiomdam-web` OCI 镜像到 GitHub Container Registry。发布需要你自己的 Git 仓库和 GitHub Actions 权限；本地开发不会自动向外部发布。

## 许可证、品牌与贡献

本项目代码使用 MIT 许可证，详见 [LICENSE](LICENSE)；第三方组件仍适用各自的许可证，详见[第三方许可说明](THIRD_PARTY_NOTICES.md)。MIT 许可证不授予商标或官方品牌背书权利，衍生发行版及第三方托管服务请遵守 [TRADEMARK.md](TRADEMARK.md)。本项目按尽力而为方式维护，提交 PR 前请先阅读 [CONTRIBUTING.md](CONTRIBUTING.md)。