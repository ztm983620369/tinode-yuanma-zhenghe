# PocketBase (IdP) → Tinode (Chat) integration (方案 1: PB JWT 换 Tinode 票)

目标：**PocketBase 负责注册/登录/账户生命周期（大哥）**，Tinode 仅负责 IM（小弟）。  
客户端拿到 **PocketBase `auth token` (JWT)** 后，用它登录 Tinode（一次性“换票”），Tinode 返回自己的 `token`（用于后续快速重连）。

本工作区提供了一个 PocketBase 自定义可执行（`pb-tinode/`），实现 Tinode `rest` authenticator 所需的回调端点：`/_tinode/auth|link|rtagns`。

---

## 0) 本地源码一键验收

如果你当前机器上已经有本地 MySQL（root 可通过 unix socket 登录），直接运行：

```bash
cd /root/pb-tinode-workspace
bash dev/e2e_local.sh
```

这个脚本会做以下事情：

- 编译 `pb-tinode/`
- 编译 `tinode-chat/tinode-db` 与 `tinode-chat/server`（`mysql` tag）
- 创建临时 MySQL 数据库和账号
- 初始化 Tinode schema
- 启动 PocketBase（`127.0.0.1:8090`）与 Tinode（`127.0.0.1:6060`）
- 创建 PB superuser
- 创建 `users` auth collection
- 创建测试用户并完成：
  - PB password login -> JWT
  - Tinode `scheme=pb` 登录
  - Tinode 二次 `scheme=pb` 登录复用同一 UID
  - Tinode `scheme=token` 登录复用同一 UID

默认使用的临时路径：

- PocketBase data: `/tmp/pb_tinode_e2e_pb_data`
- Tinode config: `/tmp/tinode_pb_e2e.conf`
- Tinode DB config: `/tmp/tinode_db_pb_e2e.conf`

可覆盖环境变量：

- `PB_HTTP_ADDR`, `PB_PUBLIC_URL`
- `TINODE_HTTP_ADDR`, `TINODE_PUBLIC_URL`
- `MYSQL_HOST`, `MYSQL_PORT`, `MYSQL_DB`, `MYSQL_USER`, `MYSQL_PASS`
- `TINODE_REST_KEY`
- `TINODE_ALLOWED_AUTH_COLLECTIONS`

---

## 0.0.1) 单机控制目录

如果你想把“单机运行控制面”集中在一个目录里，不去关心 `dev/`、`pb-tinode/`、`tinode-chat/` 的分散结构，直接用：

```bash
cd /root/pb-tinode-workspace/single-node
cp env.example env.sh
bash start.sh
```

这个目录说明见：

- [single-node/README.md](/root/pb-tinode-workspace/single-node/README.md)

---

## 0.1) 本地源码公网常驻启动

如果你不是做一次性验收，而是要直接把服务以源码方式跑起来并对外提供访问，使用：

```bash
cd /root/pb-tinode-workspace
PUBLIC_HOST=119.45.226.7 bash dev/start_public.sh
```

停止：

```bash
cd /root/pb-tinode-workspace
bash dev/stop_public.sh
```

这个启动脚本会：

- 编译 `pb-tinode`、`tinode-db`、`tinode-server`
- 初始化/检查 MySQL schema
- 启动 PocketBase 到 `0.0.0.0:8090`
- 启动 Tinode 到 `0.0.0.0:6060`
- 保持 `/_tinode/*` 只允许本机来源访问

注意：

- `PUBLIC_HOST` 只是对外展示和你给前端/客户端使用的地址，不参与本机探活。
- 真正能否从公网访问，还取决于云安全组、机房防火墙、`ufw`/`iptables` 是否放行 `8090/tcp` 与 `6060/tcp`。

---

## 1) 组件与信任边界

- **PocketBase**
  - 负责：注册、登录、发放 PB JWT、验证 PB JWT。
  - 暴露：`/_tinode/*`（必须只允许 Tinode 服务访问）。
  - 后台可见：`tinode_links` collection，用于管理 PB 用户与 Tinode UID 的绑定关系。
- **Tinode**
  - 负责：消息、会话、订阅、群组等 IM 能力。
  - 认证：对外只暴露 `scheme = "pb"`（内部映射到 Tinode 的 `rest` authenticator）。

### 关键安全要求（必须做）

1. **`/_tinode/*` 端点不得暴露给公网客户端**（强烈建议反向代理 ACL/内网网段限制）。
2. `/_tinode/*` 要求 query 参数 `key`，必须与 PocketBase 环境变量 `TINODE_REST_KEY` 一致。
3. `TINODE_REST_KEY` 必须是随机长串（建议 ≥ 32 字符）。

---

## 2) PocketBase 自定义服务（pb-tinode）

代码位置：`pb-tinode/`

### 启动

```bash
cd /root/pb-tinode-workspace/pb-tinode

# 生成一个强随机 key（示例）
# 注意：这个 key 会放进 Tinode 的 `server_url` query 参数里，必须是 URL-safe（不要出现 '+' '/' '=' 等字符）。
export TINODE_REST_KEY="$(head -c 32 /dev/urandom | base64 | tr '+/' '-_' | tr -d '=\n')"

# 可选：如果你的环境 GOPROXY 不稳定
export GOPROXY="https://proxy.golang.org,direct"

go run . serve --http 127.0.0.1:8090
```

### 数据结构

PocketBase 数据库中会自动创建表：`tinode_user_links`

用途：存储 `PB(authCollectionId+recordId) <-> Tinode(uid)` 绑定关系，用于后续登录直接返回 Tinode UID。

---

## 3) Tinode 配置

已在示例配置里直接改好（你只需要把 `CHANGE_ME` 改成与 `TINODE_REST_KEY` 相同的值）：

- `tinode-chat/server/tinode.conf`

关键点：

- `auth_config.logical_names`：
  - `"pb:rest"`：对外暴露 `pb` scheme
  - `"rest:"`、`"basic:"`、`"anon:"`：禁用这些 scheme 的对外访问
- `auth_config.rest.server_url`：
  - 指向 PocketBase：`http://127.0.0.1:8090/_tinode/?key=CHANGE_ME`
- 关闭 Tinode 自己的账号 GC / credential 验证（避免误删 / 误要求 Tinode 邮件验证）：
  - `acc_validation.email.required: []`
  - `acc_gc_config.enabled: false`

---

## 4) 客户端登录流程（PB JWT → Tinode token）

### Step A：PocketBase 登录拿 JWT

客户端按 PocketBase 标准方式登录（用户名密码 / OAuth / OTP 等），得到 `token`（JWT）。

### Step B：用 PB JWT 登录 Tinode（scheme=pb）

Tinode 协议里 `secret` 是 `[]byte`，JSON 表现为 **base64 字符串**。  
因此你需要把 **PB JWT 作为字节数组** 再 base64 一次传给 Tinode。

示意（伪代码）：

```text
pbJwt = "<PocketBase auth token>"
tinodeLogin.secret = base64(pbJwt.bytes)
tinodeLogin.scheme = "pb"
```

Tinode 登录成功后会返回 `ctrl.params.token`（Tinode token）。  
后续重连可以继续用 `scheme="token"`，或再次用 `scheme="pb"`（取决于你的产品策略）。

---

## 5) 端点契约（Tinode REST authenticator）

PocketBase 侧实现了这些 POST 端点（`use_separate_endpoints=true`）：

- `/_tinode/auth`：用 PB JWT 找到/创建 Tinode 账号
- `/_tinode/link`：首次创建 Tinode 账号后回调绑定 UID
- `/_tinode/rtagns`：返回受限 tag namespace（`email`, `pb`）

其余端点（`add/upd/del/gen/checkunique`）返回 `err:"unsupported"`（按 IdP 逻辑不允许 Tinode 侧做账号生命周期操作）。

---

## 6) Tinode 权限链路（ACL / AccessMode）怎么接入

你提到的这组权限字母：

- 加入 `J`
- 读取 `R`
- 写入 `W`
- 获取通知/在线状态 `P`
- 批准/踢人/封禁 `A`
- 分享/邀请 `S`
- 删除消息（硬删） `D`

在 Tinode 里叫 **AccessMode**（访问模式位图）。它有一个很关键的设计：

### 6.1 `want` / `given` / `mode` 三者关系

每一个 **用户-话题（topic）** 订阅关系（subscription）都有两套权限：

- `want`：用户自己“想要”的权限（请求值）
- `given`：话题管理员（owner/approver）“给你”的权限（授予值）
- `mode`：最终生效权限 = `want & given`（按位与）

所以 Tinode 的权限不是“只写一个字符串就完事”，而是一个双向协商模型。  
这也非常适合接入 PD（大哥）做“管控/组合”：PD 控制 `given`，用户侧可控 `want`（你也可以在产品策略上让客户端不要随便改 want）。

### 6.2 “PD 侧可控”的落点：写 `given`

Tinode 协议里更新权限有两个入口：

- `{set.sub.mode}`：
  - **当 `set.sub.user` 为空**：更新“自己的 want”
  - **当 `set.sub.user` 非空**：更新“对方的 given”（也就是管理员改别人权限）
- `{del what="sub"}`：删除订阅（踢人），需要 `A`

因此要把权限链路接入 PD，最实用/稳定的方案就是：

> 由 PocketBase（PD 控制面）发起 Tinode 协议调用，直接更新 subscription 的 `given`。

---

## 7) PocketBase 控制面：Tinode ACL 网关 API（superuser）

为了让 PD 侧能“增删改查管控”，本工作区在 `pb-tinode/` 里额外加了一组 **仅 superuser 可调用** 的控制面 API：

> 路由前缀：`/api/tinode/*`（必须带 PocketBase superuser token）

### 7.1 需要的环境变量

`pb-tinode` 需要知道 Tinode 的访问地址与 API key（长轮询入口）：

- `TINODE_PUBLIC_URL`：Tinode HTTP 地址（默认 `http://127.0.0.1:6060`）
- `TINODE_API_KEY`：Tinode API key（默认 demo key `AQEAAAABAAD_rAp4DJh05a1HAwFT3A6K`）

为了让控制面在 Tinode 侧“有权限执行管理员操作”，`pb-tinode` 会在 PocketBase 的某个 auth collection 里确保存在一个 **服务账号**（默认在 `users`）：

- `TINODE_SERVICE_AUTH_COLLECTION`：服务账号所在 auth collection（默认 `users`）
- `TINODE_SERVICE_EMAIL`：服务账号 email（默认 `tinode-admin@local.test`，不存在会自动创建）
- `TINODE_SERVICE_RECORD_ID`：可选，直接指定服务账号 record id（用于锁死到某个账号）
- `TINODE_SERVICE_AUTH_LEVEL`：服务账号在 Tinode 内部使用的权限级别，默认 `root`

以及在“按 PB recordId 指定成员”时的默认 auth collection：

- `TINODE_DEFAULT_AUTH_COLLECTION`：默认 `users`

> 注意：如果你在 `TINODE_ALLOWED_AUTH_COLLECTIONS` 里做了白名单限制，需要把 `TINODE_SERVICE_AUTH_COLLECTION` 也加入白名单，否则服务账号无法用 `scheme=pb` 登录 Tinode。

### 7.2 API：创建话题（群/频道）

`POST /api/tinode/topics`

Body（示例）：

```json
{
  "kind": "grp",
  "public": { "fn": "项目群 A" },
  "defacs": { "auth": "JRWPS", "anon": "N" }
}
```

返回：

```json
{ "topic": "grpXXXXXXX" }
```

说明：

- 这个 topic 是由“服务账号”创建，因此服务账号是 owner（具备全权限），后续可稳定管控成员权限。

### 7.3 API：新增/更新成员权限（写 given）

`PUT /api/tinode/topics/{topic}/members`

Body（两种选法，二选一）：

1) 用 PocketBase auth record 定位成员（推荐）：

```json
{ "pb_collection": "users", "pb_record_id": "RECORD_ID", "mode": "JRWP" }
```

2) 直接给 Tinode userId：

```json
{ "tinode_user_id": "usr2il9suCbuko", "mode": "JRWPA" }
```

说明：

- `mode` 是 Tinode 的 **given** 值（你给 TA 的权限），例如：
  - 普通成员：`JRWPS`
  - 只读成员：`JR`
  - 管理员（可审批/踢人）：`JRWPA` 或 `JRWPAS`（按你的策略）
  - 禁言（不能发）：去掉 `W`，例如 `JRPS`
  - 禁止加入/直接封禁：`N`（不含 J）
- 如果指定的是 PB recordId，但此人从未登录过 Tinode，网关会先用 PB token 帮他“预创建/预绑定”一次（触发 Tinode 侧建号与 `tinode_links` 绑定），再写权限。

### 7.4 API：踢人（删除订阅）

`DELETE /api/tinode/topics/{topic}/members`

Body 同上（用 PB record 或 Tinode userId 定位）：

```json
{ "pb_collection": "users", "pb_record_id": "RECORD_ID" }
```

### 7.5 这条链路能覆盖哪些“增删改查管控”？

- 增：`POST /api/tinode/topics` + `PUT members`（创建群/频道、邀请成员）
- 删：`DELETE members`（踢人）、或者把 `mode` 设为 `N`（封禁）
- 改：`PUT members` 改 `mode`（即时生效）
- 查：`GET /api/tinode/topics/{topic}/members?limit=1024`（返回订阅列表 + 当前 `acs.want / acs.given / acs.mode`）

---

## 8) 真正可视化落地：用 PocketBase Collections 做 Tinode 的“提线木偶”

如果你希望完全依托 PocketBase 的“老大”前后端来做可视化管控（不做独立控制台），最稳的方式是：

1. 在 PocketBase 里维护**业务态**（群、成员、角色、期望权限）
2. 用 PocketBase 的 Record hooks 把这些变更**同步到 Tinode**（创建 topic、写 `given`、踢人）

本工作区已经内置了两张集合（启动 `pb-tinode` 时会自动创建/补字段）：

### 8.1 `tinode_topics`（群/话题表）

字段（核心）：

- `topic_id`：Tinode 真实 topic id（`grp...` / `chn...`），**自动生成**；你不需要手工填
- `kind`：`grp` / `chn`
- `name`：群名称
- `owner`：Relation -> `users`（业务上的群主，不等于 Tinode owner）
- `public_info`：JSON（群公告、群头像 URL 等）
- `defacs`：Text（默认权限，作为 `defacs.auth`；`defacs.anon` 固定为 `N`）

行为（强一致，执行失败则创建/更新会失败）：

- 创建 `tinode_topics` record：会在 Tinode 里创建对应 topic，并把 `topic_id` 写回这条记录
- 更新 `name/public_info/defacs`：会同步到 Tinode 的 `set.desc`
- 删除 `tinode_topics`：会先删除 Tinode topic，再删除 PB record

可选行为：

- 如果设置 `TINODE_AUTO_OWNER_MEMBER=true`：创建 `tinode_topics` 后会自动在 `tinode_members` 里为 `owner` 补一条成员记录（`role=owner`），方便“群主默认在群里”

### 8.2 `tinode_members`（成员与权限表）

字段（核心）：

- `topic`：Relation -> `tinode_topics`
- `user`：Relation -> `users`
- `tinode_uid`：Tinode uid（11 位 base64url），自动填充（用于脱离 users 也能删成员）
- `role`：`owner/admin/member/muted/readonly`（业务角色）
- `given_mode`：Tinode `given` 字母串（例如 `JRWPAS`、`JR`、`N`），这是最终落到 Tinode 的控制值

行为（强一致，执行失败则创建/更新会失败）：

- 创建 `tinode_members`：会把该用户“邀请/赋权”到 Tinode topic（写 `given_mode`）
  - 如果用户从未登录过 Tinode，会先通过 PB token 触发一次 Tinode 建号与 `tinode_links` 绑定
- 更新 `given_mode` / `topic` / `user`：会同步到 Tinode（必要时先踢旧的再加新的）
- 删除 `tinode_members`：会先在 Tinode 踢人（删订阅），再删除 PB record
- 如果 `tinode_topics.owner` 发生变化：
  - 新 owner 会自动在 `tinode_members` 中升为 `role=owner`
  - 旧 owner 若原本是 `role=owner`，会自动降为 `role=admin`
  - 这个迁移会和 `tinode_topics` 更新一起执行，避免 owner 字段和成员表脱节

`role` 到 `given_mode` 的默认映射（你也可以手工改 `given_mode` 覆盖）：

- `owner/admin` -> `JRWPAS`
- `member` -> `JRWPS`
- `muted` -> `JRPS`
- `readonly` -> `JR`

### 8.3 `tinode_user_controls`（任意用户统一控制表）

这张表用于**不依赖 topic / member 关系**直接控制任意用户，解决“历史账号、绕过业务表的账号、纯 Tinode 账号”不能从老大哥侧统一封禁的问题。

字段（核心）：

- `user`：Relation -> `users`
- `tinode_uid`：Tinode uid（自动回填）
- `tinode_user_id`：Tinode user id，例如 `usr_vko4wwh1C0`（自动回填）
- `desired_state`：`ok` / `susp`
- `notes`：运营/风控备注

行为（强一致 + 自修复）：

- 创建/更新 `tinode_user_controls`：会立刻把用户状态同步到 Tinode
  - `desired_state=susp`：实时封禁，并由 Tinode 主动踢掉该用户在线会话
  - `desired_state=ok`：实时解封
- 删除 `tinode_user_controls`：
  - 只有当 `desired_state=ok` 时才允许删除
  - 若仍为 `susp`，会拒绝删除，防止“PB 删了控制记录但 Tinode 还在封禁”造成状态漂移
- 系统每分钟会跑一次 reconcile，把 `desired_state` 重新压回 Tinode，修复历史脏数据或手工改库带来的漂移

### 8.4 `tinode_messages`（后台发消息表）

这张表把 “PocketBase 后台写一条记录” 变成 “Tinode 真正发出一条消息”。

字段（核心）：

- `topic`：Relation -> `tinode_topics`
- `topic_id`：Tinode topic id（自动回填）
- `from_user`：可选，Relation -> `users`
  - 不填：由服务账号直接发（适合系统消息 / 运营消息）
  - 填了：服务账号以 Tinode root 身份 `obo` 该用户发消息
- `content`：JSON，Tinode `pub.content`
- `head`：JSON，Tinode `pub.head`
- `no_echo`：是否不给发送侧回显
- `notes`：后台备注

行为：

- 创建 `tinode_messages`：会立刻向 Tinode 对应 topic 发出消息
- `tinode_messages` 记录是不可修改、不可删除的，作为后台审计日志使用

### 8.5 批量状态控制 API

除了直接编辑 `tinode_user_controls`，还提供 superuser API 方便批量操作：

`POST /api/tinode/users/state`

Body 示例：

```json
{
  "desired_state": "susp",
  "user_ids": ["pb_user_id_1", "pb_user_id_2"],
  "tinode_user_ids": ["usr_vko4wwh1C0"],
  "notes": "batch suspend"
}
```

行为：

- `user_ids`：会自动 upsert 到 `tinode_user_controls`
- `tinode_user_ids`：
  - 如果能映射回 PB 用户，也会固化到 `tinode_user_controls`
  - 如果是历史/孤立 Tinode 用户，则直接一次性下发到 Tinode

### 8.5.1 用户踢线 API（不改最终状态）

`POST /api/tinode/users/kick`

Body 示例：

```json
{
  "user_ids": ["pb_user_id_1"],
  "tinode_user_ids": ["usr_vko4wwh1C0"]
}
```

语义：

- 这个动作的目标是**断开在线会话**，不是封禁
- 如果用户当前目标态/实际态已经是 `susp`，会维持 `susp`
- 如果用户当前是 `ok`，系统会做一次临时 `susp -> ok` 切换来强制踢线，然后恢复最终状态
- 这个动作不会写入 `tinode_user_controls` 的最终 `desired_state`

### 8.6 批量成员 ACL API

为了做批量加人/改权限/移除，提供 superuser API：

`POST /api/tinode/topics/{topic}/members/batch`

其中 `{topic}` 可以传：

- `tinode_topics.id`
- 或真实 Tinode `topic_id`（如 `grpXXXX`）

Body 示例：

```json
{
  "items": [
    { "pb_record_id": "user_a", "role": "owner" },
    { "pb_record_id": "user_b", "role": "readonly" },
    { "tinode_user_id": "usr_vko4wwh1C0", "mode": "N", "remove": true }
  ]
}
```

行为：

- 如果能映射到 `users` + `tinode_topics`，会优先落到 `tinode_members` 作为持久控制面
- 如果是历史/孤立 Tinode 用户，或者没有对应 PB 关系，则退化为一次性直控 Tinode
- 返回值会区分：
  - `upserted`
  - `removed`
  - `direct`
  - `unresolved`

### 8.6.1 批量 topic 删除 API

`POST /api/tinode/topics/delete`

Body 示例：

```json
{
  "topic_refs": ["tinode_topics_record_id", "grpXXXXXXX"]
}
```

语义：

- 如果 `topic_ref` 能映射到 `tinode_topics` 记录：
  - 会通过 PocketBase 删除这条记录
  - 同时级联删除相关的 `tinode_members`、`tinode_messages`
  - Tinode 远端 topic 也会一起删除
- 如果 `topic_ref` 只是一个裸 Tinode `topic_id`：
  - 会做一次性远端删除
  - 不会影响 PocketBase 的业务记录

### 8.6.2 批量 topic 元数据更新 API

`POST /api/tinode/topics/patch`

Body 示例：

```json
{
  "items": [
    {
      "topic_ref": "tinode_topics_record_id",
      "name": "新群名",
      "defacs": "JR",
      "public_info": { "announcement": "updated" }
    }
  ]
}
```

语义：

- 如果 `topic_ref` 能映射到 `tinode_topics`：
  - 会通过 PocketBase 更新这条 record
  - 自动复用现有 hook，把 `name/public_info/defacs/owner` 同步到 Tinode
- 如果 `topic_ref` 是裸 `topic_id`：
  - 只做一次性远端 `set.desc`
  - 不支持直接改 `owner`

### 8.6.3 目标成员同步 API

`POST /api/tinode/topics/{topic}/members/sync`

Body 示例：

```json
{
  "items": [
    { "pb_record_id": "user_a", "role": "owner" },
    { "pb_record_id": "user_b", "role": "readonly" }
  ],
  "prune_missing": true
}
```

语义：

- 这个接口要求 `{topic}` 是受管的 `tinode_topics` 记录（不能只传裸 `topic_id`）
- 它会把一份“目标成员清单”收敛成实际状态：
  - 已存在的成员会更新 `role/given_mode`
  - 缺少的成员会补上
  - `prune_missing=true` 时，不在目标清单里的现有成员会被删除
- 如果清单中有且仅有一个 `role=owner`，`tinode_topics.owner` 也会被同步更新

### 8.7 你在后台怎么操作（最短链路）

1) PocketBase Dashboard（`/_/`）里创建/编辑 `tinode_topics`
2) 在 `tinode_members` 里增删改成员与 `given_mode`
3) 在 `tinode_user_controls` 里直接封禁/解封任意用户
4) 在 `tinode_messages` 里直接给群发消息
5) 需要批量处理成员时走 `POST /api/tinode/topics/{topic}/members/batch`
6) 需要按目标成员清单收敛时走 `POST /api/tinode/topics/{topic}/members/sync`
7) 需要批量更新 topic 配置时走 `POST /api/tinode/topics/patch`
8) 需要批量处理用户状态时走 `POST /api/tinode/users/state`
9) 需要只踢线不封禁时走 `POST /api/tinode/users/kick`
10) 需要批量删除 topic 时走 `POST /api/tinode/topics/delete`
11) Tinode 侧立即生效（权限链路完成闭环）
