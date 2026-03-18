# Tinode开箱版

这个仓库是一个可直接发布的 Tinode 单仓库整合版，目标是：

- 保留完整源码
- 产出不包含 MySQL 二进制的开箱发行版
- 下载发行版后，在目标机器上只依赖本地已有的 MySQL 服务即可启动
- 不要求目标机器再下载 Go、Node、npm 依赖或前端构建工具

## 仓库结构

- `src/tinode-chat`: Tinode 服务端与数据库初始化源码
- `src/tinode-webapp`: Web 前端完整源码
- `src/tinode-js`: Tinode JS SDK 完整源码
- `packaging/release-template`: 发行版模板文件
- `scripts/build_release.sh`: 构建 Linux amd64 发行版
- `tests/verify_release.sh`: 在本机反复清空安装并验证发行版

## 发行版特性

发行版内包含：

- 预编译 `tinode`
- 预编译 `init-db`
- 已打包好的静态前端资源
- 一键安装、启动、停止、状态检查、日志查看、卸载脚本

发行版内不包含：

- `mysqld`
- MySQL 数据目录
- Docker

## 构建

```bash
bash scripts/build_release.sh v1.0.0
```

输出目录：

- `dist/tinode-box-linux-amd64-v1.0.0`
- `dist/tinode-box-linux-amd64-v1.0.0.tar.gz`

## 安装发行版

在目标机器解压后执行：

```bash
bash install.sh --mysql-dsn 'root:你的密码@tcp(127.0.0.1:3306)/tinode?parseTime=true&collation=utf8mb4_0900_ai_ci'
```

如果本机 MySQL 允许 root 通过 Unix Socket 无密码访问，也可以直接：

```bash
bash install.sh
```

常用命令：

```bash
bash start.sh
bash stop.sh
bash status.sh
bash logs.sh
bash uninstall.sh
```

## 说明

- 发行版默认使用你提供的 MySQL DSN 直接初始化和运行 Tinode，不再额外创建应用账号。
- 如果你要切到专用数据库账号，只需要把 `config/tinode.conf` 和 `config/tinode-db.conf` 的 DSN 改成对应账号即可。
