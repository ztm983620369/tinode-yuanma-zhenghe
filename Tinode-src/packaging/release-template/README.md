# Tinode 开箱发行版

这个目录是最终发布给服务器直接解压使用的发行版模板。

## 目标

- 不包含 MySQL 二进制
- 不依赖 Docker
- 不要求目标服务器再安装 Go、Node、npm
- 只要目标服务器本机已经有可用的 MySQL 服务，就能直接安装运行

## 最快安装

```bash
bash install.sh --mysql-dsn 'root:你的密码@tcp(127.0.0.1:3306)/tinode?parseTime=true&collation=utf8mb4_0900_ai_ci'
```

如果本机 MySQL 支持 root 通过 Unix Socket 访问：

```bash
bash install.sh
```

## 常用命令

```bash
bash start.sh
bash stop.sh
bash status.sh
bash logs.sh
bash uninstall.sh
```
