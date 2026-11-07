# AxiomDAM 桌面端

[English](README.md)

基于 Wails **v3.1.0** 构建的跨平台桌面 GUI。它复用 `../web/src` 中的 React 工作台，并通过 Go bindings 直接调用本地服务。本桌面应用不会启动或连接 AxiomDAM HTTP API 服务，也不需要 PostgreSQL。

## 本地存储

应用会在本机保存 SQLite 素材目录，以及 Perkeep 官方 localdisk 内容寻址存储中的原始文件：

- macOS：`~/Library/Application Support/AxiomDAM`
- Windows：`%AppData%\AxiomDAM`
- Linux：操作系统用户配置目录下的 `AxiomDAM`

设置 `AXIOMDAM_DESKTOP_DATA_DIR` 可使用其他本地目录。请将 catalog 和 `blobs/` 目录放在一起备份。复制整个数据目录前，请先退出 AxiomDAM。Web/API 部署使用独立的数据库和 blob 目录；此桌面应用不会导入或同步服务器 catalog。

在应用中修改位置，请打开 **Settings → Local Storage**。这里会显示当前目录和默认目录，并可通过 Finder、文件资源管理器或 Linux 桌面默认文件管理器打开当前目录。输入目标路径并点击 **Move data and use this location**。目标目录必须为空，且不能与当前数据目录或设置目录重叠；请先完成或取消正在进行的上传。AxiomDAM 会暂停自动同步、复制完整的本地数据目录、重新打开并校验 catalog 与 Perkeep 存储，然后切换到新位置。旧目录会保留为恢复副本；确认迁移后的素材库正常后，可手动删除旧目录。新路径保存在数据目录之外，并会在下次启动时继续使用。`AXIOMDAM_DESKTOP_DATA_DIR` 环境变量优先级更高，设置该变量时目录在 Settings 中为只读。

## 可选 AWS S3 同步

点击左下角齿轮打开 **Settings**，启用云同步，然后填写已有 S3 bucket、所在区域和可选的对象前缀。可选 AWS profile 从标准 AWS shared config/credentials 文件读取凭证；也支持环境变量凭证及受支持的角色凭证提供方。应用不会索取或保存 access key 或 secret key。请在 S3 bucket 上配置加密。

为所选 AWS 身份授予 bucket 范围的 `s3:ListBucket`，以及配置前缀范围的 `s3:GetObject` 和 `s3:PutObject`。应用不需要 `s3:DeleteObject` 权限，不会创建 bucket，也不会删除旧版本或 blob。AWS 凭证和 S3 生命周期/保留策略需在 AxiomDAM 之外配置；旧 catalog 版本和未被引用的 blob 会持续占用 bucket 空间。

云端 manifest 通过 S3 条件写入发布。Catalog 快照使用不可变版本；Perkeep blob 使用内容引用作为对象键。应用运行期间每 45 秒检查一次自动同步。空白安装会拉取现有云端 catalog；本地修改会上传为新版本。如果本机和另一台设备都在上次共享版本之后发生了修改，同步会报告冲突并停止，不会自行选择一方覆盖另一方。**Upload this computer** 和 **Download cloud copy** 是显式操作；下载前会先保存本地 SQLite 恢复快照。

云端 catalog 与本地 AWS profile 的选择独立于服务器部署。S3 同步不会连接、导入或发布到 AxiomDAM HTTP/Postgres 服务。所有设备必须使用相同的 bucket、区域、前缀和云端 library。请分别备份 S3 bucket 和每台电脑的本地数据目录。

桌面界面复用共享工作台功能，包括多文件上传和去重、网格/列表浏览、搜索与筛选、标签和自定义字段、集合、版本、关系、回收站/恢复、容量状态、元数据导出以及可选的 S3 同步。文件内容通过 Wails asset handler 从本地 Perkeep 存储流式读取；元数据操作使用内置 SQLite catalog。

分享记录固定到特定文件版本，可设置过期时间并撤销，也支持应用内预览。由于此版本没有网络监听器，数据只保存在本机，分享链接只能在创建它的本地安装中使用，不是供其他设备访问的公开链接。如需对外分享，请使用服务器部署版。

## 构建与运行

安装 Go 1.27.3 或更高版本、Node.js 22.12 或更高版本，以及对应平台所需的 Wails 前置依赖。安装指定版本的 Wails CLI：

```sh
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
wails3 doctor
```

从仓库根目录使用 Make target，在打包前重新构建共享 Web UI。直接进行 Wails 开发时，请切换到本目录：

```sh
make desktop-dev
make desktop-build
make desktop-test
```

修改 Go service 方法后，在仓库根目录运行 `make desktop-bindings` 重新生成 bindings。

macOS 发布版本以 macOS 13 或更高版本为目标，并需要 Xcode Command Line Tools。Windows 构建需要 WebView2 runtime。Linux 构建需要 GTK 3 和 WebKit2GTK 4.1 开发库。请在目标平台上构建对应安装包；发布构建不依赖实验性的 CGO-free Wails 后端。

`dist/.keep` 可确保在干净 checkout 且前端尚未构建时，Go 测试仍能编译。生产构建会用打包后的 React UI 替换 `frontend/dist` 内容。