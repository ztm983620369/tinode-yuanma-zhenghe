# 会话交接文档

## 1. 项目目标

这个工作区的目标是把：

- `PocketBase` 作为业务控制面
- `Tinode` 作为即时通信执行面
- `pb-tinode` 作为两者之间的胶水层 / 控制层

整合成一套“由老大哥控制、Tinode 实时执行”的系统。

一句话：

- `PocketBase` 负责业务真相
- `Tinode` 负责实时执行
- `pb-tinode` 负责把 PB 的记录变化翻译成 Tinode 的真实协议动作

---

## 2. 当前整体架构

主要目录：

- `pb-tinode/`
  - PocketBase 自定义服务
  - 负责 PB <-> Tinode 的认证、控制、同步
- `single-node/`
  - 单机运行入口
  - 用于公共访问 / 常驻运行
- `dev/`
  - 本地验收、启动、压测脚本

关键链路：

1. 用户先登录 `PocketBase`
2. 拿到 PB token
3. 再通过 `scheme=pb` 登录 `Tinode`
4. `pb-tinode` 负责把 PB 的业务集合操作同步成 Tinode 的协议动作

---

## 3. 已实现的控制面

### 3.1 PocketBase 集合

目前已经接入的核心集合：

- `tinode_links`
  - PB 用户和 Tinode UID 的桥接表
- `tinode_topics`
  - 受控的群 / 频道 / 话题
- `tinode_members`
  - 群成员和权限控制表
- `tinode_user_controls`
  - 用户总控表，负责 `ok / susp`
- `tinode_messages`
  - 后台消息下发表

这些集合不是普通业务表，而是“控制记录”：

- 新建 / 修改 / 删除记录，本身就是在对 Tinode 执行操作

### 3.2 已实现 API

目前的 superuser API：

- `POST /api/tinode/topics`
- `POST /api/tinode/topics/patch`
- `POST /api/tinode/topics/delete`
- `GET /api/tinode/topics/{topic}/members`
- `PUT /api/tinode/topics/{topic}/members`
- `DELETE /api/tinode/topics/{topic}/members`
- `POST /api/tinode/topics/{topic}/members/batch`
- `POST /api/tinode/topics/{topic}/members/sync`
- `POST /api/tinode/users/state`
- `POST /api/tinode/users/kick`

---

## 4. 当前控制语义

### 4.1 `tinode_topics`

这张表负责群本身：

- 建群
- 改群名
- 改 `defacs`
- 改 `owner`
- 删群

### 4.2 `tinode_members`

这张表负责成员和权限：

- 新建 = 拉人进群
- 修改 = 调整权限
- 删除 = 踢出群

常用角色到底层权限映射：

- `owner/admin` -> `JRWPAS`
- `member` -> `JRWPS`
- `readonly` -> `JR`
- `muted` -> `JRPS`

真正起作用的是 `given_mode`。

### 4.3 `tinode_user_controls`

这张表负责用户总控：

- `desired_state = ok`
- `desired_state = susp`

这是封禁 / 解封的统一入口。

### 4.4 `tinode_messages`

这张表负责后台发消息：

- 新建一条记录 = 实际向 Tinode 发出一条消息

---

## 5. Owner 迁移语义

`tinode_topics.owner` 不是摆设，改它会自动同步成员表：

- 新 owner -> `role=owner`
- 旧 owner 如果原来是 owner -> 自动降成 `role=admin`

这块已经做了自动迁移逻辑，避免业务 owner 和成员权限脱节。

---

## 6. 删除语义

删除受管 topic 时，应同时清理：

- `tinode_topics`
- 关联的 `tinode_members`
- 关联的 `tinode_messages`
- Tinode 远端 topic

当前这块语义已经打通，但在高并发压测下仍有稳定性问题，见后文。

---

## 7. 当前运行状态

单机运行入口：

- `single-node/start.sh`
- `single-node/stop.sh`

当前公开入口：

- PocketBase：`http://119.45.226.7:8090`
- Tinode：`http://119.45.226.7:6060`

当前 PocketBase 超级管理员：

- 邮箱：`983620369@qq.com`
- 密码：写在 `single-node/env.sh`

注意：

- `single-node/env.sh` 已创建，用于持久化新管理员配置
- `TINODE_SERVICE_AUTH_LEVEL` 设计上应保持为 `root`

---

## 8. 本轮核心改动文件

### 8.1 控制逻辑

- `pb-tinode/main.go`
- `pb-tinode/tinode_gateway.go`
- `pb-tinode/tinode_acl_routes.go`
- `pb-tinode/tinode_lp_client.go`
- `pb-tinode/tinode_puppet_schema.go`
- `pb-tinode/tinode_puppet_hooks.go`
- `pb-tinode/tinode_service_pool.go`

### 8.2 Tinode 行为修复

- `tinode-chat/server/sessionstore.go`

### 8.3 运维 / 文档 / 验证

- `dev/e2e_local.sh`
- `dev/start_public.sh`
- `dev/load_real.go`
- `single-node/env.example`
- `single-node/env.sh`
- `single-node/README.md`
- `INTEGRATION.md`

---

## 9. 已验证通过的能力

### 9.1 在线真实环境验证通过

已在线验证：

- `topics/create`
- `topics/patch`
- `members/batch`
- `members/sync`
- `messages/create`
- `users/state`
- `topics/delete` 在低竞争 / 手工验证场景下是通的
- `users/kick` 单独回归时，长轮询能收到 `205 evicted`

### 9.2 隔离 e2e 验证通过

`dev/e2e_local.sh` 已覆盖并通过：

- PB -> Tinode 认证
- topic 创建
- member 创建
- 后台发消息
- 用户 suspend / restore
- batch 用户状态控制

---

## 10. 真实环境压测现状

压测脚本：

- `dev/load_real.go`

### 10.1 当前稳定的链路

在真实运行环境下，以下链路基本稳定：

- `users/create`
- `topics/create`
- `topics/patch`
- `members/batch`
- `members/sync`
- `messages/create`
- `users/state`

### 10.2 仍不稳定的链路

目前高并发混合压测下，仍然不够工业级稳定的：

- `users/kick`
- `topics/delete`

### 10.3 当前观察到的失败形态

典型表现：

- 请求在大约 `15s` 左右卡住
- PocketBase 返回 `500`
- 日志显示是：
  - `pb-tinode -> Tinode longpoll` 控制请求超时

这意味着：

- 大部分控制链路已经能跑
- 但 `kick/delete` 这两类高价值动作，在混合压力下仍然有架构级瓶颈

---

## 11. 已经定位并修过的 bug

已经处理过的问题：

- 长轮询 `kick` 以前会让客户端看到 `403 invalid or expired session`
  - 已改成在单独回归场景下能收到 `205 evicted`
- `304 already subscribed` 以前被误判为失败
  - 已在多个 attach 路径里修正
- `tinode_user_controls` 的应用结果字段会被后续保存覆盖掉
  - 已修
- `tinode_members` 删除路径有一个服务会话未释放
  - 已修
- 启动脚本里 `grpc_listen` 固定端口冲突
  - 已支持可配置端口

---

## 12. 当前仍然存在的核心工业级问题

剩余主问题只有两个：

1. `users/kick`
2. `topics/delete`

它们的共同点：

- 都依赖 `pb-tinode -> Tinode` 的控制面会话
- 在高并发混合压测中仍可能超时

当前判断：

- 这不是 PocketBase 普通 CRUD 的问题
- 也不是基础集合设计问题
- 更像是 **Tinode longpoll 作为高频控制通道本身不够稳**

也就是说：

- 现状已经能上线试用
- 但不能宣称“完全工业级完成”

---

## 13. 下一步最推荐的方向

优先级最高的建议：

1. 不再把 `users/kick / users/state / topics/delete` 主要依赖在 Tinode longpoll 控制通道上
2. 改用更稳定的控制通道
   - 首选：`Tinode gRPC root`
3. 替换后重新跑真实环境高强度压测
4. 增加更细粒度指标：
   - 服务会话池使用情况
   - 控制请求超时率
   - 每类操作的 P50 / P95 / P99

---

## 14. 后台操作速记

### 14.1 在 PocketBase 后台里

- `tinode_topics`
  - 管群本身
- `tinode_members`
  - 管群里的人和权限
- `tinode_user_controls`
  - 管整个用户是否封禁
- `tinode_messages`
  - 管后台发消息

### 14.2 API 批处理入口

- `POST /api/tinode/topics/{topic}/members/batch`
- `POST /api/tinode/topics/{topic}/members/sync`
- `POST /api/tinode/users/state`
- `POST /api/tinode/users/kick`
- `POST /api/tinode/topics/patch`
- `POST /api/tinode/topics/delete`

---

## 15. 新会话接手时必须注意

- 启动前先检查是否有遗留 `/tmp/tinode-server` 进程
- 如果 `single-node/start.sh` 说 Tinode 启动了，但 `:6060` 没监听：
  - 优先看 `single-node/runtime/tinode.log`
- 如果需要避开 gRPC 冲突：
  - `TINODE_GRPC_ADDR=:46060 bash single-node/start.sh`

---

## 16. 当前一句话状态

现在这套东西已经不是演示品了。

它已经是一套可以用的：

- PB 驱动的 Tinode 控制面
- 支持群、成员、权限、用户状态、后台消息

但还没有到“高并发下完全工业级稳如老狗”的程度。

剩余最关键的问题只剩：

- `users/kick`
- `topics/delete`

下个会话如果继续，最值得做的事就是：

- 把这两类动作从 Tinode longpoll 控制链路切到更稳定的控制通道（优先 gRPC root）
