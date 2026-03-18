# Android 运行时身份/权限/封禁状态适配规范

最后更新：2026-03-18

这份文档用于交给另一个 AI 或工程师直接落地实现。

目标不是修注册，不是修 PB 登录，不是修建群。

目标是：

当云端在用户正在聊天时改变了用户身份、权限、成员关系、会话状态、账号状态时，Android 客户端不要把这些变化误判成“异常 topic”，更不要直接 `finish()` / 退回主界面 / 显示和崩溃一样的空白异常页。

要做到：

1. 深度匹配当前服务端语义
2. 在消息页内部平滑处理状态变化
3. 区分账号级状态和 topic 级状态
4. 区分软变化和硬变化
5. 只在真正需要时才退出聊天页

---

## 1. 现象与结论

### 1.1 用户感知问题

当前 Android 客户端在以下场景中体验异常：

- 群里当前用户被从 `owner/admin` 降为普通成员
- 当前用户在群里被改成只读/禁言
- 当前用户在聊天时被踢出群
- 当前用户正在聊天时，云端删除 topic
- 当前用户在聊天时被 `users/kick`
- 当前用户在聊天时被 `users/state=susp`

用户现象：

- 聊天页会直接回主界面
- 或显示一个和异常几乎一样的 “topic 无效” 页面
- 或详情页直接 `finish()`
- 看起来像客户端出错，而不是服务端状态变化

### 1.2 结论

当前代码最大的问题不是没有 UI 控件，而是：

1. **消息页只监听当前 topic，自身不监听 `me` topic 的运行时状态变化**
2. **服务端驱动的状态变化被混在“invalid topic”或“本地 detach”里处理**
3. **多个 fragment 在 `mTopic == null` 时直接 `finish()`**
4. **全局 `onLogin` 回调没有区分成功/失败状态码**

所以现在的退出行为不是“业务设计”，而是“状态机缺失 + 错误分层不清”。

---

## 2. 必须匹配的服务端语义

这部分不是猜测，是当前工作区服务端真实语义。

### 2.1 `users/kick`

控制面：

- `POST /api/tinode/users/kick`

当前会话交接文档明确说明：

- [`/root/pb-tinode-workspace/SESSION_HANDOFF.md`](/root/pb-tinode-workspace/SESSION_HANDOFF.md)
- `users/kick` 单独回归时，长轮询可收到 `205 evicted`

因此客户端必须支持：

- 收到 `205 evicted`
- 将其解释为“当前会话被踢下线”
- 不应把它当成“topic 无效”

### 2.2 `users/state = susp`

控制面：

- `POST /api/tinode/users/state`

当前真实行为：

- 用户再次用 `scheme=pb` 登录 Tinode 时，服务端返回 `403 permission denied`

因此客户端必须支持：

- 账号级封禁是“账号状态变化”
- 不是“当前 topic 无效”
- 应走账号阻断 / logout / block screen 语义

### 2.3 群内权限变化 / owner 迁移

当前服务端支持：

- `tinode_topics.owner`
- `POST /api/tinode/topics/{topic}/members/batch`
- `POST /api/tinode/topics/{topic}/members/sync`

owner 迁移与 ACL 变化并不会天然等于“用户已离开 topic”。

对于客户端来说，这类变化属于：

- **软状态变化**
- 应在当前聊天页内部刷新按钮、菜单、输入框、资料页
- 不应自动退出

### 2.4 服务器删除 topic 或当前用户不再属于 topic

当前服务端在这类场景下，客户端最终可能遇到：

- topic attach 返回 `404`
- `pres what=\"GONE\"`
- `pres what=\"TERM\"`
- `ctrl 205 evicted`

这些都不应该再统一映射成：

- `topic_not_found_or_invalid`

必须细分。

---

## 3. 当前代码根因分析

下面是当前源码里导致问题的关键点。

### 3.1 MessageActivity 只监听当前 topic，不监听 `me` topic 的关键变化

文件：

- [`app/src/main/java/co/tinode/tindroid/MessageActivity.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/MessageActivity.java)

现状：

- `MessageActivity` 有 `TListener`
- 这个 listener 挂在当前 `mTopic`
- 但 `MessageActivity` 没有一个真正的 `MeListener`
- 它在 `onLogin()` 里只调用：
  - `UiUtils.attachMeTopic(MessageActivity.this, null);`

也就是：

- 确保 `me` topic 被 attach
- **但没有注册任何 me-topic 回调**

这会直接导致：

- 当前用户在群里的 ACL 变化如果经由 `me` topic 下发，聊天页拿不到事件
- 当前用户被从群里移除，如果变化首先体现在 `me` topic，聊天页拿不到事件

对应代码点：

- [`MessageActivity.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/MessageActivity.java)
  - `LoginEventListener.onLogin(...)`

### 3.2 `TListener` 没有实现 `onLeave()`

文件：

- [`MessageActivity.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/MessageActivity.java)
- [`Topic.java`](/root/pb-tinode-workspace/tindroid/tinodesdk/src/main/java/co/tinode/tinodesdk/Topic.java)

当前事实：

- SDK 层 `Topic.Listener` 提供了 `onLeave(boolean unsub, int code, String text)`
- 但 `MessageActivity.TListener` 没有实现它

这意味着：

- `205 evicted`
- `TERM`
- 本地 `leave`

全部不会在消息页形成精确 UI 反馈。

### 3.3 SDK 会在某些服务端事件上主动触发 `topicLeft(...)`

关键路径：

- [`Tinode.java`](/root/pb-tinode-workspace/tindroid/tinodesdk/src/main/java/co/tinode/tinodesdk/Tinode.java)
  - `ctrl 205 + text=evicted` -> `topic.topicLeft(unsub, code, text)`
- [`Topic.java`](/root/pb-tinode-workspace/tindroid/tinodesdk/src/main/java/co/tinode/tinodesdk/Topic.java)
  - `pres TERM` -> `topicLeft(false, 500, "term")`

`topicLeft(...)` 会：

- 清掉 `mAttached`
- `notifyLeave(...)`
- `clearListeners()`

因此：

- 如果 app 层没有在 `onLeave()` 抢到并处理
- 这个状态很快就丢了

### 3.4 `topicAttach()` 把 `404` 直接映射到 `FRAGMENT_INVALID`

代码位置：

- [`MessageActivity.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/MessageActivity.java)

当前逻辑：

- `mTopic.subscribe(...)`
- 如果失败且 code == 404
- 直接 `showFragment(FRAGMENT_INVALID, null, false)`

这会把以下不同业务语义混成一个页面：

- topic 真不存在
- 当前用户已被移除
- topic 已被云端删除
- 当前 topic 本地对象过期

这就是现在“看起来像异常”的根因之一。

### 3.5 InvalidTopicFragment 是一个空异常页

文件：

- [`InvalidTopicFragment.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/InvalidTopicFragment.java)
- [`fragment_invalid_topic.xml`](/root/pb-tinode-workspace/tindroid/app/src/main/res/layout/fragment_invalid_topic.xml)

当前页面只有一句：

- `topic_not_found_or_invalid`

它没有：

- 状态原因
- 当前权限信息
- 重试
- 返回群列表
- 重新登录
- 联系群主
- 群已解散 / 你已被移除 / 当前只读 等区分

### 3.6 多个二级 fragment 在 `mTopic == null` 时直接 `finish()`

文件：

- [`TopicGeneralFragment.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/TopicGeneralFragment.java)
- [`TopicInfoFragment.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/TopicInfoFragment.java)
- [`TopicSecurityFragment.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/TopicSecurityFragment.java)

当前问题：

- 这些 fragment 自己重新去 `Cache.getTinode().getTopic(name)`
- 一旦拿到 null，就 `activity.finish()`

这会放大任何运行时状态波动：

- topic 被标记删除
- topic 被移除缓存
- host 还没来得及切状态页

最终表现就是：

- 用户感觉像被“异常踢出”

### 3.7 LoginEventListener 对失败登录不做区分

文件：

- [`MessageActivity.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/MessageActivity.java)
- [`ChatsActivity.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/ChatsActivity.java)
- [`FindFragment.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/FindFragment.java)

当前问题：

- `onLogin(int code, String txt)` 被调用时
- 代码默认直接继续 attach topic / me topic
- 不判断 code 是否是 2xx

这会导致：

- 账号被封 `403`
- token 失效 `401`
- 用户记录丢失 `404`

时仍然尝试继续 attach，后续会落成更多奇怪 UI 行为。

### 3.8 一个极容易引入的新坑：本地 detach 也会触发 `onLeave()`

必须特别注意：

- [`MessageActivity.topicDetach()`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/MessageActivity.java)
- 会主动调用 `topic.leave()`

而 SDK 里：

- [`Topic.leave(false)`](/root/pb-tinode-workspace/tindroid/tinodesdk/src/main/java/co/tinode/tinodesdk/Topic.java)
- 成功后也会触发 `topicLeft(...)`
- 进而触发 `notifyLeave(...)`

所以如果另一个 AI 只是简单实现 `onLeave()`：

- 本地切 topic
- Activity 销毁
- 本地返回上一级

这些正常行为也会被误判成“服务器把我踢了”。

这必须通过 **本地 detach 原因标记** 解决。

---

## 4. 当前代码里已经有的“可复用能力”

不要重复发明 UI。

### 4.1 MessagesFragment 已经支持根据权限禁用 composer

文件：

- [`MessagesFragment.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/MessagesFragment.java)

已有逻辑：

- `updateFormValues()`
- 根据 `mTopic.isWriter() / isBlocked() / isDeleted()`
- 计算 `canWrite`
- 调用 `mComposer.applyTopicPresentation(...)`

这说明：

- “只读/禁言/删除时禁用输入框”
- 已经有 UI 承载能力

问题不在 UI 能不能画，而在：

- 没有在正确时机触发这段刷新

### 4.2 TopicGeneral / TopicInfo / TopicSecurity 都已有 `notifyDataSetChanged()`

这些详情页已经能根据当前 `mTopic` 的最新状态刷新：

- owner / manager / sharer
- sub count
- 菜单显示
- 权限显示

所以权限变化不应该强退。

正确做法应是：

- 让 host 在状态变化时通知它们刷新

### 4.3 ChatsActivity 已经有完整的 me-topic 监听器

文件：

- [`ChatsActivity.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/ChatsActivity.java)

事实：

- 聊天列表页有自己的 `MeListener`
- 它会监听 `onPres / onMetaSub / onSubsUpdated / onContUpdated`

这进一步证明：

- 当前问题不是 SDK 完全没能力
- 而是消息页没有对齐到同样的模型

---

## 5. 服务端事件 -> 客户端目标行为矩阵

这一节必须按这个矩阵实现，不能随意发挥。

| 服务端变化 | 客户端当前行为 | 正确目标行为 |
|---|---|---|
| 当前用户从 owner/admin 降为 member | 经常不及时更新；某些页重进后像异常 | 留在当前聊天页；立即刷新 toolbar、菜单、详情页；composer 根据写权限同步变化 |
| 当前用户被改成 readonly / muted | 有时只有发送失败提示 | 留在当前聊天页；立即禁用输入区；给出明确状态文案 |
| 当前用户被踢出群 | 常被混成 invalid topic 或直接返回列表 | 留在当前 Activity；显示“你已被移出群聊”状态页；允许返回聊天列表 |
| 当前群被删除 | 常被混成 invalid topic | 留在当前 Activity；显示“群已解散/已删除”状态页；保留本地历史可读（如果缓存存在） |
| 当前 session 被 `users/kick` | 可能表现成异常断线 | 显示“当前设备已被下线”；如果账号仍可登录，允许自动恢复；不要当 topic 错误处理 |
| 当前账号被 `users/state=susp` | 可能继续 attach topic，后续乱套 | 识别为账号级阻断；退出到登录/阻断页；不要显示 invalid topic |
| 当前 topic ACL 变化来自 `me` topic | MessageActivity 经常收不到 | 必须监听 `me` topic 并把与当前 topic 相关的变化桥接到 UI |

---

## 6. 设计原则

### 6.1 先分层

必须先把运行时变化分成两层：

1. **账号级状态**
   - 登录失效
   - 封禁
   - 账号删除
   - 当前 session 被踢

2. **topic 级状态**
   - 权限变化
   - 群成员关系变化
   - 群被删除
   - topic 临时不可用

账号级和 topic 级绝对不能共用一个 “invalid topic” 页面。

### 6.2 再区分软变化/硬变化

**软变化**：

- owner -> member
- admin -> member
- 可写 -> 只读
- muted
- sharer / manager 能力变化

软变化目标：

- 不离开当前页
- 只刷新 UI

**硬变化**：

- 被移出群
- 群已删除
- 当前 session 被驱逐
- 账号被封

硬变化目标：

- 不直接 `finish()`
- 要给明确状态页/阻断页

### 6.3 host 统一收口

不能让每个 fragment 自己决定 `finish()`。

应该由 `MessageActivity` 作为状态机 owner：

- 统一接收服务端状态事件
- 统一切换页面状态
- 子 fragment 只负责渲染

---

## 7. 必做改造清单

下面这部分就是给另一个 AI 的实现清单。

### 7.1 在 MessageActivity 引入运行时状态模型

文件：

- [`MessageActivity.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/MessageActivity.java)

新增：

```java
enum TopicRuntimeStateKind {
    LIVE,
    READONLY,
    MUTED,
    REMOVED,
    EVICTED,
    DELETED,
    TEMP_UNAVAILABLE,
    ACCOUNT_BLOCKED,
    SESSION_KICKED
}

final class TopicRuntimeState {
    TopicRuntimeStateKind kind;
    int code;
    String reason;
    boolean keepHistory;
    boolean allowRetry;
}
```

要求：

- `MessageActivity` 内部保存一个 `mRuntimeState`
- 所有服务端驱动状态变化都只能更新这个状态
- UI 切换只能从这个状态出发

### 7.2 替换 InvalidTopicFragment 为可解释状态页

当前：

- `FRAGMENT_INVALID`
- `InvalidTopicFragment`
- 只会显示 “topic not found or invalid”

要求：

- 保留 fragment 入口名也可以
- 但页面必须升级为通用状态页

建议新名字：

- `TopicStateFragment`

至少支持这些状态文案：

- 你已被移出群聊
- 当前会话已被下线
- 群已解散
- 当前账号已被停用
- 当前话题暂时不可用，请重试
- 当前仅可浏览，不能发送消息

至少支持这些操作按钮：

- 返回聊天列表
- 重试进入
- 重新登录（仅账号级）

### 7.3 MessageActivity 必须添加 me-topic 监听器

当前错误：

- `UiUtils.attachMeTopic(MessageActivity.this, null)`

要求：

- 新增 `MessageActivity.MeListener extends UiUtils.MeEventListener`
- 真正挂到 `me` topic

必须监听：

- `onPres`
- `onMetaSub`
- `onSubsUpdated`
- `onContUpdated`

过滤规则：

- 只处理和当前 `mTopicName` 相关的事件

重点场景：

1. `pres.src == currentTopic`
2. `contact == currentTopic`
3. `sub.topic == currentTopic`
4. 当前 topic 被 `GONE`

### 7.4 MessageActivity.TListener 必须实现 `onLeave(...)`

要求：

- 实现 `onLeave(boolean unsub, int code, String text)`
- 不允许默认吞掉

推荐映射：

- `text == "evicted"` 或 `code == 205`
  - `SESSION_KICKED` 或 `REMOVED`，取决于是否 topic 级
- `text == "term"`
  - `TEMP_UNAVAILABLE`
- `unsub == true`
  - 结合本地动作标记判断是本地主动退群还是服务器移除

### 7.5 必须区分“本地 detach”与“服务端 leave”

这是硬要求。

当前危险点：

- `topicDetach()` 自己就会 `topic.leave()`

必须新增：

```java
enum LocalDetachReason {
    NONE,
    ACTIVITY_DESTROY,
    TOPIC_SWITCH,
    USER_LEAVE,
    USER_DELETE
}
```

行为约束：

- 在调用 `topic.leave()` 前设置本地原因
- 在收到对应 `onLeave()` 后消费并清空
- 本地原因不应触发状态页

否则会引入新的回退 bug。

### 7.6 重新定义 topicAttach() 的错误分流

文件：

- [`MessageActivity.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/MessageActivity.java)

当前错误：

- `404 -> FRAGMENT_INVALID`

要求改成：

- `404`
  - 解释为 topic 已不存在 / 当前用户已不再属于 topic
  - 走 `REMOVED` 或 `DELETED`
- `403`
  - 解释为无权进入或只剩浏览能力
  - 若本地仍有缓存则保留历史并只读显示
- `401`
  - 不进入 invalid
  - 交给账号级处理
- `502/503/504`
  - 解释为临时不可用
  - 允许 retry

### 7.7 不允许 TopicGeneral/Info/Security 继续直接 `finish()`

文件：

- [`TopicGeneralFragment.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/TopicGeneralFragment.java)
- [`TopicInfoFragment.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/TopicInfoFragment.java)
- [`TopicSecurityFragment.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/TopicSecurityFragment.java)

要求：

把：

```java
if (mTopic == null) {
    activity.finish();
    return;
}
```

替换成：

```java
if (mTopic == null) {
    ((MessageActivity) activity).handleMissingTopicFromChild();
    return;
}
```

即：

- 子 fragment 不再拥有退出权
- host 决定显示状态页还是保留消息页

### 7.8 用现有 MessagesFragment 能力实现“平滑只读”

文件：

- [`MessagesFragment.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/MessagesFragment.java)

不要重做输入区 UI。

当前已有能力：

- `updateFormValues()`
- 基于 `mTopic.isWriter() / isBlocked() / isDeleted()`
- 调 `mComposer.applyTopicPresentation(...)`

要求：

- 在 `me` topic 的 ACL 更新后也触发这段刷新
- 群主降级、只读、禁言都不离页
- 只变更 composer 和提示文案

### 7.9 所有 onLogin 回调必须只在 2xx 时继续 attach

文件：

- [`MessageActivity.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/MessageActivity.java)
- [`ChatsActivity.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/ChatsActivity.java)
- [`FindFragment.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/FindFragment.java)

当前错误：

- 登录失败也继续 attach me/topic

要求：

```java
if (code >= 200 && code < 300) {
    // attach me/topic
} else {
    // account-level error handling
}
```

建议映射：

- `401`: token invalid / expired
- `403`: account blocked / forbidden
- `404`: me/user missing

---

## 8. 推荐实现方案

### 8.1 最小实现路径

按这个顺序做，不要跳：

1. 给 `MessageActivity` 增加 `mRuntimeState`
2. 升级 `InvalidTopicFragment` 为通用状态页
3. 给 `MessageActivity` 增加 `MeListener`
4. 实现 `TListener.onLeave(...)`
5. 加本地 detach 原因标记
6. 改 `topicAttach()` 错误映射
7. 把 3 个 topic 子 fragment 的 `finish()` 去掉
8. 只在 2xx 登录成功时 attach

### 8.2 强烈建议复用 ChatsActivity 的 MeListener 思路

参考：

- [`ChatsActivity.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/ChatsActivity.java)

因为它已经证明：

- `me` topic 监听模式是可行的

只是消息页目前没接。

### 8.3 推荐新增 host 方法

在 `MessageActivity` 增加这些方法：

```java
private void setRuntimeState(TopicRuntimeState state)
private void renderRuntimeState()
private void clearRuntimeState()
private void handleTopicSoftStateChange()
private void handleTopicHardStateChange(int code, String reason)
void handleMissingTopicFromChild()
```

这样其他 fragment 不需要自己理解服务端语义。

---

## 9. 验收矩阵

另一个 AI 交付后，必须用下面这些场景验证。

### 9.1 群主降级为成员

服务端操作：

- 改 `tinode_topics.owner`
- 或 `members/batch`

期望：

- 当前聊天页不退出
- toolbar 权限相关 UI 立即变化
- 群设置页重新打开后展示新角色
- composer 仍按实际写权限工作

### 9.2 当前用户被改成只读/禁言

期望：

- 当前聊天页不退出
- 输入框/发送按钮立即禁用
- 顶部或底部有清晰状态提示

### 9.3 当前用户被移出群

服务端操作：

- `members/batch remove=true`
- 或 `members/sync prune_missing=true`

期望：

- 不直接 finish
- 显示“你已被移出群聊”
- 可返回聊天列表
- 若本地有历史，可继续浏览历史

### 9.4 当前 session 被 `users/kick`

期望：

- 不显示 generic invalid topic
- 显示“当前设备已被下线”或同级文案
- 如账号仍有效，允许恢复

### 9.5 当前账号被 `users/state=susp`

期望：

- 不停留在 topic 异常页
- 走账号级阻断
- 登录恢复逻辑不应继续 attach topic

### 9.6 群被删除

期望：

- 当前聊天页显示“群已解散/已删除”
- 不直接退回主界面

---

## 10. 非目标

这次不要顺手扩 scope：

- 不修注册
- 不修 PB 改密/找回密码
- 不改后端协议
- 不重做整个导航结构
- 不重构 ChatsActivity 全部监听器

只修：

- **运行时状态变化适配**

---

## 11. 交给另一个 AI 的执行提示词

可以把下面这段直接发给另一个 AI：

```text
请严格按 /root/pb-tinode-workspace/tindroid/PB_TINODE_ANDROID_RUNTIME_STATE_SYNC_SPEC.md 落地实现。

任务目标：
1. 修复 Android 在聊天过程中被云端修改身份/权限/成员关系/账号状态时的异常退出问题
2. 重点改 MessageActivity、MessagesFragment、InvalidTopicFragment、TopicGeneralFragment、TopicInfoFragment、TopicSecurityFragment
3. 必须新增 MessageActivity 的 me-topic listener
4. 必须实现 TListener.onLeave()
5. 必须区分本地 detach 与服务端 leave
6. 禁止继续用 activity.finish() 处理运行时 topic 缺失
7. 只在登录 2xx 时继续 attach me/topic

交付标准：
- owner -> member 不退出
- readonly/muted 不退出，只禁用输入
- 被移出群时显示状态页，不是 generic invalid
- users/kick 不显示异常页
- users/state=susp 走账号级阻断
```

---

## 12. 这份文档覆盖之前的零散建议

如果你只给另一个 AI 一份文档，给这一份。

这份文档优先于我之前在对话里给过的零散运行时状态建议。  
之前那种“口头分析”不要再作为实施依据。
