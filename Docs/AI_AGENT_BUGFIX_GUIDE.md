# AI Agent 架构理解与 Bug 修复手册（DNF 90CN · ServerS5A3 & PurpleMagic）

本文档专为接手本项目的 **AI 编程助手**（Claude Code、Codex、Gemini / Antigravity、Cursor、Windsurf、GitHub Copilot 等）与协作者编写，旨在让 AI 在不依赖私有上下文的前提下，快速建立完整架构心智模型、精准定位协议/状态机 Bug、避开已知底层深坑，并安全完成验证与发布。

---

## 1. 全栈双仓架构与职责边界

整套 90CN（`official-24.9` / V221 客户端配套）系统由两个**严格解耦**的公开仓库组成：

| 仓库 | 核心模块 | 职责范围 | 绝对边界红线 |
| --- | --- | --- | --- |
| **`ServerS5A3`**<br>（本仓） | `go-server/cmd/server/dnf90`<br>`go-server/internal/services/dnfbridge`<br>`go-server/internal/modules/dnf`<br>`deploy/docker`<br>`resource-recipes/client-features-native` | • Go 游戏服务端（账号登录令牌核验、120 频道目录、城镇同屏、组队 UDP 中继、副本/团本结算）<br>• 领域状态机与 MariaDB 11.8 增量事务（角色、背包、装备、任务、邮件、拍卖、公会）<br>• `70S2A3 × 90JP` AI 假人生态（主城摆摊/分解/社交/乱入 + `bot_ecosystem_party.go` 虚拟组队）<br>• 客户端原生 x86 插件源码 `BotPartyAI.cpp`（`BotPartyAI.dll`） | 1. **严禁**把 GM Web 页面或 GM 服务实现塞回本仓（提交前必须通过 `python scripts/check_server_boundary.py`）<br>2. `go-server/` 保持纯源码；`Script.pvf`、数据库、日志、`.env`、编译产物（`DNF90Server_linux`、`*.dll`、`*.exe`）一律不入库 |
| **`PurpleMagic`**<br>（配套仓） | `gateway/` (`PlayerGateway`, `GMService`, `GMIndex`)<br>`gm-console/` (Vue/Vite 静态前端)<br>`launcher/` (Flutter + Windows 登录器) | • 玩家外网网关（注册/登录转发、频道引导代理、客户端 `1.2.4` 插件与资源差分在线热更 `launcherhub`）<br>• 独立 GM 后台服务、同代 `Script.pvf` 物品/任务索引构建器 `GMIndex` 与 Web 控制台 | 1. `gateway/` 是独立 Go Module，构建期不跨目录引用 `ServerS5A3` 源码<br>2. 玩家公网监听端口与 GM 管理鉴权端口物理分离；任何生产 Token、私钥、服务器 IP 严禁入库 |

### `ServerS5A3` 代码分层速览

```text
go-server/
├── cmd/server/dnf90/                  # DNF90Server 主程序入口（含 go127_sql_fix.go 进程级 SQL 锁修复）
├── cmd/party-udp-relay/               # 独立/内嵌组队 P2P UDP 中继器
├── cmd/scratch/migrate86jp/           # 跨端角色与存档迁移工具
└── internal/
    ├── app/dnf90/                     # 唯一依赖注入与服务组装根（Composition Root）
    ├── platform/
    │   └── eventloop/                 # 每个游戏 TCP 会话绑定的单线程优先级事件循环（Loop）
    ├── services/dnfbridge/            # 【核心桥接层】TCP 帧收发、协议编解码、包序控制、当前客户端兼容与 AI 假人生态
    │   ├── online_player_manager.go   # 城镇区域同屏可见性、mode0 外观快照单飞缓存与广播
    │   ├── quest_*.go                 # 任务协议层（op21 可接列表、op31 接取、op32 放弃、op33 触发、op34 完成、op574 快照）
    │   ├── mailbox_*.go / joust_*.go  # 邮件 PVF 容器路由、旧邮件期限/类型修补、在线新邮件提醒（op63）
    │   ├── dungeon_*.go / party_*.go  # 选图进图（op15/16）、刷怪掉落、翻牌结算、组队同步
    │   └── bot_ecosystem_*.go         # 主城 160+ AI 假人、龙袍/115 暖暖换装、智能拍卖、社交喊话、虚拟组队（BPA1 v2）
    └── modules/dnf/                   # 【核心领域层】纯业务规则与原子仓储事务（不直接操作 socket）
        ├── dnfenum/                   # CmdPacket / NotiPacket 协议号枚举定义（查 opcode 第一入口）
        ├── pvf/                       # 运行时 Script.pvf / Script.pvf.img 解析器
        ├── quest/                     # 任务目录解析、前置/互斥预检、3×9-bit 触发器计算、结算事务（finish_owner.go）
        ├── mail/                      # 邮箱开关/收发/提取事务（owner.go）与 0x61 邮件页二进制序列化（body.go）
        ├── inventory/ & itemplacement/# 背包槽位分配与跨容器路由
        └── repository/mysql/          # MariaDB 增量持久化与多表 Unit-of-Work 事务封装
resource-recipes/
└── client-features-native/plugins/BotPartyAI/
    ├── BotPartyAI.cpp                 # V221 DNF.exe 32 位原生 AI 队友插件（拦截 0x7F31 BPA1 帧生成真实职业/时装队友）
    └── build_bot_party_ai.bat         # 自动寻路 MSVC x86 编译脚本
```

---

## 2. 游戏内 Bug 现象 → 代码 / 协议号 (`CmdPacket`) / 数据表 定位矩阵

接到玩家反馈时，**先按现象查下表直接切入权威代码与 PVF 定义**，不要盲猜：

| 玩家反馈现象 | 关键 Opcode / 协议帧 | 首查代码文件 | 关联数据库表 / PVF 节点 |
| --- | --- | --- | --- |
| **登录卡住、掉线后 10 秒内重登提示失败** | HTTP `/api/account/login` + 游戏首包令牌绑定 | `dnfbridge/account_login_replacement.go` (`authenticateRemoteLogin`)<br>`dnfbridge/account_api.go` | 日志搜 `stage=old_session_cleanup`：说明**上一个会话的 `eventloop` 协程卡死未退出**，先抓卡死栈，不要改认证逻辑 |
| **双人进同一城镇/频道瞬间卡死，单人正常** | 城镇同屏 `USERINFO` `mode0` 广播 | `dnfbridge/online_player_manager.go` (`loadOrBuildTownDisplayMode0`, `EnterArea`) | 检查 `mode0CacheMu`、`m.mu`、`session.townMu` 是否违反叶锁顺序或误用观察者 `transportCtx` |
| **NPC 委托里任务红字、但「任务完成」按钮亮蓝，点击无反应或报错** | `op31` 接取<br>`op33` `SetQuestTrigger`<br>`op34` `FinishQuest`<br>`op574` 激活任务快照 | `dnfbridge/quest_trigger.go`<br>`dnfbridge/quest_finish.go`<br>`modules/dnf/quest/finish_owner.go` (`ApplyFinishSettlement`)<br>`modules/dnf/quest/linked_objective.go` | 表 `dnf_quest_states`（查 `status`, `progress_value`, `extra_json`）；PVF 对应 `.qst` 的 `[type]`、`[int data]`、`[reward type]` |
| **任务列表不刷后续主线 / 无法接转职或觉醒任务** | `op21` 可接任务列表<br>`op31` 接取预检 | `modules/dnf/quest/catalog.go` (`QuestListAt`, `DecideAcceptAt`, `definitionAcceptable`, `classChangeRewardAcceptable`, `awakeningRewardAcceptable`) | 查角色的 `level`, `job`, `stats["grow_type"]`（低 4 位一转分支 `1..5`，高 4 位觉醒阶段 `0/1/2`）及前置 `[pre required quest]` |
| **点开邮箱客户端直接卡死 / 领邮件时概率闪退** | `op96` `MailboxOpen`<br>`op95` `MailboxExtractItem`<br>`class0/0x61` 邮件列表页 | `modules/dnf/mail/body.go` (`mailboxAttachmentRequiresClass26`)<br>`dnfbridge/joust_settlement_mail_expiration.go` (`reconcileCurrentMailAttachmentExpirations`)<br>`dnfbridge/mailbox_claim_type_repair.go` | 表 `dnf_mails`、`dnf_mail_attachments`、`dnf_mail_attachment_extra`（核查 `[creature]` 类附件是否缺失 `mailbox_equipment_type` 导致少写 5 字节） |
| **GM / 系统发来的邮件道具显示「已超过使用期限」无法使用，或使用时报等级/条件不符** | `op96` / `op95`<br>`op44` `UseStackable` | `dnfbridge/mailbox_pvf.go`<br>`dnfbridge/joust_settlement_mail_expiration.go` | 1. 核查 PVF `.stk` 的 `[minimum level]`（例如高级人偶要求 Lv.60/75/80，1 级号点不动属正常等级限制）<br>2. 仅声明相对 `[usable period]` 的道具若 `expire_at=0` 会被客户端渲染为已过期 |
| **邮件领出的宠物/宠物装备/勋章/守护珠/晶块进错背包栏** | `op95` 领取落槽<br>`op14` 槽位刷新 | `dnfbridge/mailbox_pvf.go` (`currentPVFItemTargetContainer`, `mailboxItemResolutionFromPVF`)<br>`modules/dnf/mail/owner.go` (`Claim`) | 容器编号：`0` 主背包（`3..8` 快捷栏，`9..64` 装备等，`354..365` 账号晶块仓）、`1` 装扮栏、`7` 宠物本体/宠装/宠物消耗品、`38` 公会勋章(`0..48`)/守护珠(`49..97`) |
| **青龙/黄龙/魂大会不出怪、双组 Buff 失效、公会无法选区、赛马进城闪退** | 运行环境开关（**假 Bug 高发区**） | 先查根 [`README.md` 常见假 BUG 速查表](../README.md#常见假-bug-与运行开关速查) 与 `deploy/templates/docker-instance.recommended.json` | 核查容器实际 `/proc/<pid>/environ`：`DNFBRIDGE_DUNGEON_TOURNAMENT=vendor`、`joust_event_enabled=false`（旧库需关活动 `2365`）、`channel_advertise_server=1` |
| **`/组队` AI 队友进图不出现、刷出白衣默认假人、换频道或进决斗场客户端闪退** | 自定义下行帧 `0x7F31` (`BPA1` v2 · 512 字节) + `op16` 选图 | `dnfbridge/bot_ecosystem_party.go`<br>`BotPartyAI/BotPartyAI.cpp` | 客户端目录 `BotPartyAI.dll` 版本是否与服务端 `BPA1` v2 同步；跨频道/进 PK 场是否触发了退队解绑清理 |

---

## 3. 五大底层技术红线与历史深坑（修改代码前必读）

### 红线一：Go 1.27 标准库 `database/sql` (`closemu.go`) 死锁防护
- **根因**：若构建机使用 Go 1.27 开发快照（`go1.27.0`），标准库新增的 `database/sql/closemu.go` (`closingMutex`) 在 `Rows.awaitDone`（调 `closemu.Lock()`）与 `Rows.Scan/Err`（调 `closemu.RLock()`）高并发交错时存在漏唤醒死锁，会导致会话协程永久挂死在 `SELECT` / `QueryRowContext` / `tx.QueryContext`。
- **强制规范**：
  1. 使用 Go 1.27 构建生产 `DNF90Server` 时，**必须**带上构建标签与链接参数：
     ```bash
     GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -tags go127_sql_bypass -ldflags="-checklinkname=0" -o DNF90Server ./cmd/server/dnf90
     ```
     该开关会激活 `go-server/cmd/server/dnf90/go127_sql_fix.go`，在 `init()` 中将进程级 `database/sql.bypassRowsAwaitDone` 置为 `true`，彻底关闭所有 `*sql.DB` / `*sql.Tx` 的异步 `awaitDone` 抢锁协程。
  2. `internal/modules/dnf/repository/mysql/` 中的 `detachGo127RowsCancel(ctx)`（覆盖 `BeginTx`、`QueryContext`、`QueryRowContext`）作为单元测试（不带 `-ldflags` 时）的第二道防线，**切勿删除**。

### 红线二：单会话 `eventloop` 与叶锁（Leaf-Lock）纪律
- **机制**：每条玩家游戏连接拥有独立的单线程事件循环（`dnf-game-session-game-XXXXXX`）。一旦该协程在某把锁或无超时 Channel 上卡住，该玩家画面即刻冻结；玩家强退重开客户端时，`account_login_replacement.go` 会等待旧会话事件循环退出，从而连续报 `login retirement wait failed stage=old_session_cleanup wait_ms=9999`。
- **强制规范**：
  1. Go 的 `sync.Mutex` / `sync.RWMutex` **不可重入**！修改 `OnlinePlayerManager` 等并发组件时，持锁方法与无锁内部方法必须严格以 `...Locked` 命名区分（例如持 `m.mode0CacheMu` 时只能调 `m.storeMode0CacheLocked(...)`，绝不能调 `m.storeMode0Cache(...)`）。
  2. `mode0CacheMu` 等叶锁内部**严禁**再调用任何可能获取 `Service.mu`、`session.townMu` 或会话绑定锁的外部方法（所有条件判定先在锁外算好布尔值再入锁）。
  3. 跨玩家共享的异步构建（如 `loadOrBuildTownDisplayMode0` 单飞构建角色外观）必须使用带 `createWriteTimeout`（3 秒）的独立 `context.Background()`，**严禁**把首个观察者自己的 `transportCtx` 传给共享构建协程（否则观察者 A 切图断线会连坐取消观察者 B，或卡死 inflight 表）。
  4. 虚拟 AI 假人会话（`session.isVirtualBot == true`）没有真实 `net.Conn`，在 `game_dproto.go` `withGameWire` 中必须直接短路返回 `nil`。

### 红线三：任务引擎 3×9-bit 触发器与 `op34` 单次回执防崩契约
- **触发器编码**：PVF 任务的 `ProgressValue` 在线协议中是 `uint32` 打包的 **3 个 9-bit 无符号剩余计数通道**（每个通道掩码 `0x1ff`，分别对应 `op33` 的 `TriggerType` `0x10`、`0x20`、`0x40`；普通标量任务使用通道 0，`TriggerType == 0`）。**剩余计数归 `0` 代表可完成结算**（切勿把 `-1` 掩成 `0x1ff = 511`，否则客户端会显示 `1 - 511 = -510`）。
- **严禁同会话重复发送 `op34` 完成回执**：当前 V221 `DNF.exe` 的完成处理器 `sub_1D32120` 在收到第一份 `op34` 成功回执后就会销毁 UI 节点；同一连接内若对同一 `(characterID, questID)` 再发第二次完成回执，客户端必在 `0x1D3340F` 触发 NULL 解引用闪退（见 `dnfbridge/quest_finish.go` 的 `currentFinishQuestAnswered` 门禁，切勿绕过）。
- **同窗口直接点「任务完成」（未先发 `op33` 直接发 `op34`）**：
  - 对接取与交付同属一个 NPC 的 `[meet npc]`（如 `3155 赛丽亚的决心`）、剧情动画 `[look cinematic]`（如 `3158`）、走位触发 `[reach the range]`（如 `3156`），客户端会在界面直接点亮「任务完成」并发送 `op34`，此时库内 `ProgressValue` 仍为 `1`，`finish_owner.go` 允许在 `ApplyFinishSettlement` 内原子归零结算。
  - 对收集类 `[seeking]`（含 50 级一次觉醒、60/65/90 左右槽与耳环开槽）及 `[seek n meet npc]`，**必须且仅在**结算事务内通过 `evaluateSeekingRequirementsAt` / `hasRequiredSeekingItemsAt` 验明背包非过期物品与金币 100% 满足 PVF 要求后，才允许将非零 `ProgressValue` 归零并执行原子扣除。
  - `[quest clear]` 主线父任务下的无奖励 `[sub]` 城镇子任务由 `quest/linked_objective.go` 统一收敛，`townLinkedObjectiveQuest` 必须同时覆盖 `"meet npc"`、`"seek n meet npc"`、`"seeking"`、`"look cinematic"` 与 `"reach the range"`（如 81 级 `3759 前往斯曼工业基地`、85 级 `3832 为了前往寂静城`）。

### 红线四：邮件 `class0/0x61` 变长行宽与 `0x77`（119 字节）道具线格式
- **5 字节错位闪退原理**：`modules/dnf/mail/body.go` 在拼装 `class0/0x61` 邮件列表快照时，普通附件写完头部后直接跟 `0x77`（119 字节）道具行；唯独 **`[creature]` 分支会多写 5 个字节（`u32 0` + `u8 0`）**。客户端按本地 `Script.pvf` 道具真实类型决定读不读这 5 字节，而 `mail/body.go` 按附件 `Extra["mailbox_equipment_type"]` 判断。
- **强制规范**：任何由系统、GM 后台或外部脚本直接写入 `dnf_mail_attachments` 的邮件默认没有 `Extra`，必须经过 `reconcileCurrentMailAttachmentExpirations`（在 `op96` 打开邮箱及 `op95` 领取前均会幂等执行）按运行时 PVF 补齐 `mailbox_pvf_kind`、`mailbox_equipment_type`、装备 `durability` 及相对 `[usable period]` 到期时间，不得关闭 `DNFBRIDGE_MAILBOX_CLAIM_TYPE_REPAIR`。

### 红线五：原生 C++ 插件 `BotPartyAI.dll` (x86) 内存与线程安全
- **架构匹配**：`DNF.exe` 为 **32 位 x86** 程序，编译 `BotPartyAI.cpp` 必须初始化 MSVC **x86** 工具链（直接运行 `build_bot_party_ai.bat`，严禁编译成 x64 DLL）。
- **Hook 铁律**：
  1. `GetName` 等高频虚表 Hook 必须保持**纯只读**返回固定缓冲区指针，严禁在 Hook 内原地改写引擎 `std::wstring` 或触发异常重试死循环。
  2. 玩家切换频道、返回选角界面或进入决斗场（PvP）时，服务端 `bot_ecosystem_party.go` 与客户端 `BotPartyAI.cpp` 必须协同清空虚拟队伍与自定义 APC 引用，防止引擎释放场景堆内存后产生野指针崩溃。

---

## 4. AI 线上排障、本地测试、构建与热更标准流程

### 4.1 线上有人游玩时的「零打扰只读排障」铁律
1. **先查在线真实玩家连接数，有人在线时严禁重启容器或发致命信号**：
   ```sh
   # 只读检查是否有真实玩家连接（排除 :3306 数据库与 :17002 内部账号 API）
   docker exec servers5a3-local-server-1 sh -c "netstat -tn | grep ESTABLISHED | grep -v ':3306' | grep -v ':17002'"
   ```
   > **警告**：**绝对不要**在有人在线时对 Go 进程执行 `kill -QUIT`！Go 运行时收到 `SIGQUIT` 打印完协程栈后会**立即终止进程**。
2. **只读取证三板斧**：
   - 查最近日志慢事件与报错：`docker logs --since 10m servers5a3-local-server-1 2>&1 | tail -n 200`
   - 查 TCP `Recv-Q`（若某条 `:100xx` 连接 `Recv-Q > 0` 持续不降，说明该会话 `eventloop` 已阻塞）
   - 查数据库线程状态：`SHOW FULL PROCESSLIST;`（若全为 `Sleep`，说明阻塞在 Go 内存锁而非 SQL 锁）
   - 若容器已开启 `DNFBRIDGE_DEBUG_PPROF=1`，直接通过宿主机回环无损拉取全量协程栈：
     ```sh
     curl -s "http://127.0.0.1:18111/debug/pprof/goroutine?debug=2" > /tmp/goroutines.txt
     ```

### 4.2 本地靶向验证与真实 `Script.pvf` 回归测试
修改代码后，按受影响领域包执行快速靶向测试（通常 1～6 秒完成）：

```powershell
cd go-server

# 1. 任务系统全量单元测试
go test ./internal/modules/dnf/quest/... -count=1

# 2. 挂载真实 Script.pvf 跑觉醒/主线/前置真档冒烟测试（可选，推荐）
$env:DNFBRIDGE_REAL_PVF_SMOKE="D:\path\to\Script.pvf"
go test ./internal/modules/dnf/quest/... -run "TestRealPVF" -count=1

# 3. 桥接层靶向测试（按改动选择 TownMode0 / OnlinePlayer / Bot / Mail / Quest）
go test ./internal/services/dnfbridge -run "TestTownMode0|TestOnlinePlayer|TestBot" -count=1

# 4. MySQL 仓储封装测试
go test ./internal/modules/dnf/repository/mysql/... -count=1

# 5. 仓库边界合规校验（确保未混入 GM 实现）
cd ..
python scripts/check_server_boundary.py
```

### 4.3 生产构建命令速查

1. **编译 Linux x64 服务端二进制（`DNF90Server`）**：
   ```powershell
   cd ServerS5A3/go-server
   # Go 1.26.x 标准构建：
   $env:GOOS="linux"; $env:GOARCH="amd64"; $env:CGO_ENABLED="0"
   go build -o ../dist/linux-amd64/DNF90Server ./cmd/server/dnf90

   # 若本机为 Go 1.27 开发版，必须启用进程级 SQL 锁绕过开关：
   $env:GOOS="linux"; $env:GOARCH="amd64"; $env:CGO_ENABLED="0"
   go build -tags go127_sql_bypass -ldflags="-checklinkname=0" -o ../dist/linux-amd64/DNF90Server ./cmd/server/dnf90
   ```

2. **编译 Windows x86 客户端原生插件（`BotPartyAI.dll`）**：
   ```bat
   cd ServerS5A3\resource-recipes\client-features-native\plugins\BotPartyAI
   call build_bot_party_ai.bat
   ```
   编译产出的 `BotPartyAI.dll` 可通过 `PurpleMagic` 网关的在线热更通道（`launcherhub` 内容版本清单）下发，玩家打开登录器即可自动增量同步，无需重下整包客户端。

### 4.4 提交公开仓库前的安全与脱敏自检清单
在执行 `git commit` / `git push` 到公开仓库前，AI **必须**逐项核验：
- [ ] `git status --short` 确认无任何编译二进制（`DNF90Server*`、`*.exe`、`*.dll`、`*.obj`、`*.lib`、`*.pdb`）、无 `Script.pvf`、无临时测试文件遗留；
- [ ] `git diff --cached` 全文扫描确认**零服务器公网/内网真实 IP、零数据库密码、零 GM/Admin Bearer Token、零 `.pem`/SSH 私钥路径**；
- [ ] 运行 `python scripts/check_server_boundary.py` 输出 `PASS`；
- [ ] 若线上正在运行游戏服，代码提交与镜像重启必须解耦——**先完成验证与代码提交，待确认无人在线或服主明确授权维护窗口后，再执行容器热更新**。
