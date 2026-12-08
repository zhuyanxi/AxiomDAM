# AxiomDAM 桌面端

[English](README.md)

基于 MyGo **v1.0.0-beta.6** 的**原生 UI（native UI）模式**跨平台桌面应用。窗口由 MyGo 自己用 Go 绘制：没有 HTML、没有 JavaScript、没有前端构建、没有 webview，也没有本地回环 HTTP 服务器。工作台通过 `native_bridge.go` 中的适配层直接调用本地 SQLite 素材目录、Perkeep 原件存储和云同步管理器。本桌面应用不会启动或连接 AxiomDAM HTTP API 服务，也不需要 PostgreSQL。

## 窗口界面

原生工作台包含：

- 素材库导航：全部素材、收藏、已分享、回收站，以及按文件类型、合集和标签浏览，数量实时来自素材目录。
- 虚拟化的网格或列表素材视图（真实缩略图），支持多选、分页与右键菜单。
- 搜索，以及文件类型、标签、自定义字段和日期筛选、排序方式与“清除筛选”。
- 素材检查器：图片/视频预览；可编辑标题、描述、收藏、标签、自定义字段和合集；版本历史（切换当前版本、导入新版本、另存任意版本）；derived_from / used_in 关联。
- 导入：系统文件选择面板或拖放操作系统文件，逐文件状态、进度、重复检测、重试与取消。
- 批量移入回收站/恢复、加入合集、创建/删除合集，以及回收站流程。
- 素材库设置：元数据概览与 NDJSON 导出、本地存储位置（打开、迁移素材库）、可选的 AWS S3 同步（设置、连接测试、立即同步、带确认的上传/下载）。
- 原生菜单栏、键盘快捷键、跟随系统的浅色/深色主题，以及结果/失败提示。

文件在进程内直接从 Perkeep 原件存储读取，因此不会有任何网络监听。窗口是一个几 MB 的单个 Go 可执行文件，启动即显示，运行时不需要网页引擎。

本阶段未包含：创建和预览分享链接（本机预览链接是 webview 模式的功能；侧边栏仍会统计并列出存在有效分享记录的素材）、音频/PDF/设计文件的应用内预览（显示缩略图与说明，视频使用系统媒体框架）、以及可拖动的侧栏/检查器分隔条。

## 本地存储

应用会在本机保存 SQLite 素材目录，以及 Perkeep 官方 localdisk 内容寻址存储中的原始文件：

- macOS：`~/Library/Application Support/AxiomDAM`
- Windows：`%AppData%\AxiomDAM`
- Linux：操作系统用户配置目录下的 `AxiomDAM`

设置 `AXIOMDAM_DESKTOP_DATA_DIR` 可使用其他本地目录。请将 catalog 和 `blobs/` 目录放在一起备份。复制整个数据目录前，请先退出 AxiomDAM。Web/API 部署使用独立的数据库和 blob 目录；此桌面应用不会导入或同步服务器 catalog。

在应用中修改位置，请打开 **Settings → Local storage**。这里会显示当前目录和默认目录，并可通过 Finder、文件资源管理器或 Linux 桌面默认文件管理器打开当前目录。输入目标路径并点击 **Move data and use this location**。目标目录必须为空，且不能与当前数据目录或设置目录重叠；请先完成或取消正在进行的导入。AxiomDAM 会暂停自动同步、复制完整的本地数据目录、重新打开并校验 catalog 与 Perkeep 存储，然后切换到新位置。旧目录会保留为恢复副本；确认迁移后的素材库正常后，可手动删除旧目录。新路径保存在数据目录之外，并会在下次启动时继续使用。`AXIOMDAM_DESKTOP_DATA_DIR` 环境变量优先级更高，设置该变量时目录在 Settings 中为只读。

## 可选 AWS S3 同步

打开 **Settings → Cloud sync**，启用云同步，然后填写已有的 S3 bucket、区域和可选的对象前缀。可选的 AWS profile 会从标准 AWS 共享配置/凭证文件中选择凭证；环境凭证和支持的 role provider 同样可用。应用从不要求或保存 access key / secret key。请在 bucket 一侧配置加密。

为所选 AWS 身份授予该 bucket 的 `s3:ListBucket` 以及配置前缀的 `s3:GetObject`/`s3:PutObject`。应用不需要 `s3:DeleteObject`，不会创建 bucket，也从不删除旧代次或 blob。请在 AxiomDAM 之外配置 AWS 凭证和 S3 生命周期/保留策略；旧 catalog 代次和未引用的 blob 会随时间内增加 bucket 存储占用。

云端清单通过 S3 条件写入发布。Catalog 快照是不可变代次；Perkeep blob 以内容引用作为对象键。应用打开期间每 45 秒自动检查同步。空安装会拉取已有云端 catalog；本地修改作为新代次上传。如果本机与另一台设备都在上次共享代次之后修改过，同步会以冲突停止而不是任选一方覆盖。**Upload this computer** 与 **Download cloud copy** 是显式操作；下载前会先保留本地 SQLite 恢复快照。

云端 catalog 与本地 AWS profile 选择独立于服务器部署。S3 同步不会连接、导入或发布到 AxiomDAM HTTP/Postgres 服务。所有设备必须使用相同的 bucket、region、prefix 和云端素材库。请独立备份 bucket 和各电脑的本地数据目录。

## 分享

Catalog 中的分享记录仍然保留版本固定、过期和可撤销语义，侧边栏的 Shared 也会统计并列出存在有效记录的素材。原生 UI 不创建或管理分享链接：此前的本机预览链接由 webview 前端及其回环资源服务器提供，而原生 UI 模式已将其移除。如需其他设备可访问的链接，请使用服务器部署或 Web 构建版。

## 构建与运行

需要 Go 1.27.3 或更高版本。MyGo 是纯 Go：无需 cgo、平台 SDK，桌面端也不需要 Node.js 或前端工具链。MyGo 用 Metal（macOS）、Direct3D 11（Windows）和 OpenGL（Linux）绘制原生 UI，运行时除操作系统外无需额外组件（Linux 需要 GTK 4）。

MyGo CLI 作为 Go tool 固定在 `go.mod` 中，全新检出无需单独安装：

```sh
cd desktop
go tool mygo doctor
```

在仓库根目录：

```sh
make desktop-dev      # 带热重载的开发应用
make desktop-build    # 生产应用包与安装程序
# make desktop-build DESKTOP_BUILD_ARGS=-skip-dmg
make desktop-test     # Go 测试
```

`go tool mygo vet`（`make check` 也会运行）会报告原生 UI 的常见错误，例如在视图函数体里只读取一次信号。

构建产物位于 `desktop/bin/<os>-<arch>/`：macOS 生成 `AxiomDAM.app` 和 DMG，Windows 生成可执行文件和 NSIS 安装程序，Linux 生成可执行文件、`install.sh`、`.deb`、`.rpm` 和 PKGBUILD。若 `hdiutil` 无法挂载可写镜像（例如某些外接卷），可使用 `go tool mygo build -skip-dmg`。macOS 最低版本通过 `mygo.json` 设置为 13.0。

## 代码结构

- `main.go` —— 入口：打开本地服务，包装为原生 API 适配层，设置菜单并打开一个原生窗口。
- `native_bridge.go` —— `nativeui.API` 适配层，封装 SQLite catalog、Perkeep 原件存储、云同步与系统文件面板。`ImportFile` 即旧的导入流水线去掉网络传输：准备媒体、写入原件与缩略图 blob、校验 SHA-256、写入 catalog。
- `nativeui/` —— 视图代码：`app.go`（状态、数据加载、选择、导航）、`shell.go`、`library.go`、`filters.go`、`inspector*.go`、`upload.go`、`collections.go`、`settings.go`，以及用 MyGo 原生 UI 测试渲染并点击真实视图的测试（`go test ./nativeui`）和无需窗口即可导出 PNG 的渲染辅助。
- `localstore/` —— SQLite catalog；`cloudsync/` —— S3 同步管理器；`storage.go`/`service.go` —— 数据目录解析、容量与生命周期。
