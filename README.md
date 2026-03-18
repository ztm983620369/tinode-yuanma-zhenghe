# Tinode 源码整合（去缓存，仅源码）

本仓库整合了两个源码树，并以目录隔离方式保留：

- `pb-tinode-workspace/`
- `Tinode-src/`

## 项目作用概览

### 1) `pb-tinode-workspace`

这是一个 PocketBase + Tinode 的整合工作区，核心目标是让 PocketBase 负责账号体系，Tinode 负责 IM 能力。

关键组成：

- `pb-tinode/`：PocketBase 自定义服务（Go），实现 Tinode REST 鉴权网关 `/_tinode/*` 与 Tinode ACL 控制面 `/api/tinode/*`。
- `tinode-chat/`：Tinode 服务端源码（Go）。
- `tinode-webapp/`：Tinode Web 客户端源码（React）。
- `tinode-js/`：Tinode JS SDK 源码。
- `tindroid/`：Tinode Android 客户端源码（Java/Kotlin + Gradle）。
- `single-node/`：单机启动、停止、E2E 验证脚本。

### 2) `Tinode-src`

这是一个 Tinode 开箱发行版工程，包含：

- Tinode 相关源码（`src/`）
- 发行模板（`packaging/release-template`）
- 构建脚本（`scripts/build_release.sh`）

目标是构建可部署发行版，同时保留完整源码结构。

## 源码保留策略

本仓库是“源码快照整合”，刻意剔除了缓存、构建产物和本机私有运行态数据。

已剔除：

- 所有嵌套 `.git/` 元数据目录
- `node_modules/`
- `.gradle/`
- Android 构建输出：`tindroid/app/build/`、`tindroid/tinodesdk/build/`
- 单机运行态目录：`single-node/runtime/`
- 机器私有配置：`single-node/env.sh`、`tindroid/local.properties`

保留原则：

- 保留源码、脚本、文档、配置模板
- 不保留缓存和本机运行态内容

## 完整性核对（清洗后）

- `pb-tinode-workspace`: 2285 files, 90,709,752 bytes
- `Tinode-src`: 978 files, 70,963,065 bytes

