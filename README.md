[![PulseFeed · Go 短视频分发与推荐系统，点击查看桌面与手机演示](docs/screenshots/discovery-cover.jpg)](#tour)

<p align="center">
  <a href="https://github.com/waiting2050/PulseFeed/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/waiting2050/PulseFeed/actions/workflows/ci.yml/badge.svg?branch=main"></a>
  　<a href="#quickstart"><strong>本地启动</strong></a>　·　<a href="#tour">界面预览</a>　·　<a href="#design">分发架构</a>　·　<a href="#verify">性能实测</a>　·　<a href="docs/routes-snapshot.md">接口文档</a>　·　<a href="#engineering">技术问答</a>　·　<a href="docs/interaction-lab.md">实战课</a>
</p>

**免安装体验**　下载仓库 ZIP 并解压，双击 [scripts/demo/index.html](scripts/demo/index.html)。播放原创短片、搜索「山」、收藏后切换到「我的收藏」。这是独立离线原型，接口和互动数据均为模拟，无需登录，刷新即重置。 可用 `index.html#moon` 直达星湖。若自行静态托管，仅需原样复制 `scripts/demo/` 下的 HTML、JPG 和 MP4，保持同目录并支持 MP4 分段请求。

[下载静态站点构建产物](https://github.com/waiting2050/PulseFeed/actions/workflows/ci.yml) · 登录 GitHub 后打开本 PR 或合入后的 main 成功运行摘要，点击 `pulsefeed-site`（保留 14 天）。解压后直接打开 `index.html`。产物只含页面与六个媒体文件。CI 用临时 HTTP 服务验证 `/PulseFeed/#moon` 和触屏播放，不自动发布 Pages。

**PulseFeed** 是用 Go 和 React 实现的短视频平台。你可以发布作品、搜索标题、连续观看，在个人主页找回点赞、收藏和看过的视频。Gin API 负责请求，独立 Worker 负责分发、互动落库与标题向量生成。项目参考 [GCFeed](https://github.com/LeoninCS/GCFeed)。

| 发布后进程退出 | 百万粉丝作者发视频 | 最新流首页缓存失效 |
| :--- | :--- | :--- |
| [事务 Outbox](#design) 保留待投递事件，Relay 继续发送 | [推拉结合](#design) 在 1 万粉丝处切换分发路径 | [同页并发回源](docs/latest-evidence.md) 实测 640 次请求只触发 10 次列表查询¹ |

¹ 本地 Latest 首页冷缓存实验，10 批 × 64 并发，每批使用独立缓存键。统计范围为列表查询，详见[测试条件](#verify)。

<a id="quickstart"></a>

## 本地启动

安装 Docker Compose 和 Node.js 20+，在**仓库根目录**依次运行。以下命令适用于 PowerShell 和 Bash，使用默认端口。导入会在本地创建演示账号和作品。

```sh
docker compose -f apps/docker-compose.yml up -d --build --wait
node scripts/seed-demo.mjs
node scripts/seed-demo.mjs --check
```

打开 [Web](http://localhost:8088)，使用终端输出的观众账号和本地 `.pulsefeed-demo-8090.json` 中的 `password` 登录。请勿分享这个文件。进入「关注」，稍等几秒后应能看到两位作者的三条短片。

[更换端口与独立演示环境](#setup) · [导入与核对说明](#demo) · [10 秒操作演示](docs/screenshots/tour.gif)

<details>
<summary>日常停启和故障检查（保留本地数据）</summary>

在仓库根目录按需运行。以下命令针对默认项目，使用自定义项目名时请保持与启动时相同。

```sh
# 查看每个服务的运行和健康状态
docker compose -f apps/docker-compose.yml ps -a
# 停止服务，保留容器和数据卷
docker compose -f apps/docker-compose.yml stop
# 再次启动已有容器
docker compose -f apps/docker-compose.yml start
```

如果 Worker 反复重启且日志出现 `lookup mysql`，先查看 MySQL、Redis 和 RabbitMQ 是否已启动。需要补建缺失容器时运行 `docker compose -f apps/docker-compose.yml up -d --wait`，再检查 [API 健康状态](http://localhost:8090/health)。

</details>

<a id="tour"></a>

## 产品演示

[桌面发现页](docs/screenshots/feed-1440.jpg) · [手机发现页](docs/screenshots/feed-390.jpg) · [桌面播放](docs/screenshots/watch-1440.jpg) · [个人主页](docs/screenshots/library-1440.jpg)

<p align="center">
  <a href="docs/screenshots/feed-1440.jpg"><img width="74%" src="docs/screenshots/feed-1440.jpg" alt="桌面端大图与网格"></a>
  <a href="docs/screenshots/feed-390.jpg"><img width="21.4%" src="docs/screenshots/feed-390.jpg" alt="手机端播放和互动"></a>
</p>

点击「立即播放」在原位观看，点标题打开详情。右上角可以切换大图和网格，浏览器会记住选择。返回同一频道时，在当前标签页恢复上次的浏览位置。

### 从发现到收藏

1. 在「发现」点作品标题，进入详情。选「沉浸」隐藏评论区，选「连播」在当前列表依次播放，倍速范围为 0.75× 到 2×。
2. 点收藏，再点头像进入「收藏」。还可以通过「点赞」和「观看历史」找回近期作品。历史按作品去重，异步写入可能延迟几秒。
3. 桌面侧栏或手机顶栏打开搜索，输入“星湖”。标题按连续文字匹配，搜索页会高亮标题中的原文匹配。搜索、点赞、收藏和观看历史每页最多 50 条，点「加载更多作品」继续浏览。收到评论或点赞后，可从消息直接进入作品。
4. 在收藏夹打开一条视频，点「下一条」或「连播」。播放顺序沿用打开时已加载的收藏列表。搜索和作者主页同理。
5. 发布超过 16 MiB 的视频时，可查看已完成分片、平均传输速度和剩余时间估算。重新选择同一文件续传时，只统计本次新增的传输量。

<p align="center">
  <a href="docs/screenshots/watch-390.jpg"><img width="38%" src="docs/screenshots/watch-390.jpg" alt="手机端作品详情、沉浸、倍速和连播"></a>
  <a href="docs/screenshots/library-390.jpg"><img width="38%" src="docs/screenshots/library-390.jpg" alt="手机端个人主页与收藏网格"></a>
</p>

播放位置、倍速和未发出的评论与发布文案保存在当前页面内存中，站内切换可恢复。刷新、关闭标签页或退出登录后清空。离开发布页后须重新选择素材。

<sub>以上为 [Chrome 自动验收](apps/web/e2e/discover.cjs) 对生产构建的截图。视频来自仓库原创素材，用户、互动计数和时间为演示数据。</sub>

<details>
<summary><strong>看 10 秒操作演示 · 播放、切换、收藏</strong></summary>

![在 Chrome 中播放星湖短片，打开详情切换作品，收藏晨光，再回到网格](docs/screenshots/tour.gif)

[查看取关后的手机空状态](docs/screenshots/empty-390.jpg)

手机上在视频上半区快速上滑看下一条、下滑返回上一条。桌面端按 ↑ / ↓ 或在视频区域滚动。接近列表末尾时会提前取下一页，遇到网络错误可按 ↓ 重试。主评论和回复均可继续加载。评论未发出时，关闭详情会先请求确认。焦点位于详情面板时可按空格播放或暂停，按 Esc 返回列表。

![桌面端登录页](docs/screenshots/access.png)

</details>

<details>
<summary><strong>查看发布工作台、个人主页和消息中心</strong></summary>

在发布页拖入视频即可本地预览，确认标题、简介与封面后再上传。上传中可以取消。视频上传成功后，如果封面上传或创建作品失败，留在本页即可复用视频继续发布。发布成功后可直接进入“我的作品”，无需等待首页缓存刷新。

![发布工作台与本地视频预览](docs/screenshots/studio.png)

<p align="center">
  <img src="docs/screenshots/mine-sm.png" width="34%" alt="手机端个人主页和新发布的作品">
  <img src="docs/screenshots/activity-sm.png" width="34%" alt="手机端点赞与关注通知">
</p>

消息支持按未读状态与类型筛选已加载的记录。点关注通知可访问对方主页，已读的互动消息也能再次打开。

</details>

<sub>发布、个人主页、点赞和关注通知来自本地测试账号的真实操作。</sub>

<a id="design"></a>

## 分发架构

<details>
<summary><strong>系统全景 · 两个 Go 进程如何协作</strong></summary>

```mermaid
flowchart TD
  web["React · Web"] --> api["Gin API"]
  api -->|"作品、事件与查询"| db[("MySQL")]
  api -->|"页缓存、计数与索引"| cache[("Redis")]
  api -->|"互动消息"| mq["RabbitMQ"]
  subgraph worker["Worker 进程"]
    relay["Outbox Relay"]
    consume["分发、互动、向量与播放事件消费者"]
  end
  db -->|"读取待发事件"| relay
  relay -->|"投递并等待确认"| mq
  mq --> consume
  consume -->|"更新关注流"| cache
  consume -->|"持久化"| db
  prom["Prometheus"] -.->|"抓取指标"| api
  prom -.->|"抓取指标"| worker
  grafana["Grafana"] -->|"查询"| prom
```

[API 组装](apps/api/internal/interfaces/http/router/router.go) · [Worker 启动](apps/api/cmd/worker/main.go) · [监控配置](apps/monitoring/prometheus.yml) · [架构说明](docs/architecture.md)

</details>

### 本轮改动与验证

以下对照以本仓库的 `7f24a42` 为起点。点击提交可以查看改动和测试，项目上游见开头的 GCFeed 链接。

| 场景 | 原先的行为 | 现在如何验证 |
| --- | --- | --- |
| [收藏连播与评论重试](https://github.com/waiting2050/PulseFeed/commit/0e71f60) | 下一条可能来自最新流，返回详情会生成新的评论键 | 收藏只有 A、C 时从 A 到 C。断开评论响应，后退重试仍用原键。 |
| [取消后的延迟重试](https://github.com/waiting2050/PulseFeed/commit/a8741fa) | 旧的点赞请求重发可能分配更高版本 | 点赞 K1、取消 K2、重放 K1，核对最终状态、版本和计数。 |
| [个人记录和搜索翻页](https://github.com/waiting2050/PulseFeed/commit/01dd1df) | 只能读取前 50 条 | 构造 51 条时间相同的记录，按作品 ID 破同分，核对两页顺序。 |

<details>
<summary><strong>为什么取消后重试旧请求不会重新点赞？</strong></summary>

```mermaid
sequenceDiagram
  participant W as 浏览器
  participant A as API
  participant D as MySQL 回执
  participant R as Redis 与投递链路
  W->>A: 点赞 K1
  A->>D: 按用户与 K1 占位
  A->>R: 更新状态并投递
  A->>D: 保存 K1 结果
  W->>A: 取消 K2
  A->>D: 为 K2 占位
  A->>R: 更新为未点赞并投递
  A->>D: 保存 K2 结果
  W->>A: 重试 K1
  A->>D: 命中已有回执
  A-->>W: 返回 K1 当时的结果，跳过写入
```

图示为携带键的正常异步路径。重放响应描述原请求的结果，当前状态以重新读取为准。缺省键只保证连续写入相同状态不会重复计数。保留期限、冲突与故障窗口见[一致性说明](docs/architecture.md)。
</details>

### 一条视频如何进入关注流

启用消息队列后，作者发布视频时，API 将作品和待投递事件写入同一个 MySQL 事务。提交后即可返回，粉丝数量决定 Worker 接下来要写多少份索引。

![Relay 将事务事件发到 RabbitMQ，Worker 为不足一万粉丝的作者写粉丝收件箱，达到一万时改写作者发件箱，读关注流时合并](docs/screenshots/fanout.svg)

| 环节 | 设计取舍 | 源码 |
| --- | --- | --- |
| 发布 | 进程在提交后退出，Relay 仍能找到待发事件。若消息已确认但状态更新失败，下轮可能重复投递。 | [事务写入](apps/api/internal/application/clip/service.go) · [Relay](apps/api/internal/application/outbox/relay.go) |
| 分发 | 粉丝少于 **1 万**时，按批写入每位粉丝的 Redis Inbox。达到阈值后只写作者的 Redis Outbox，减少发布时的写入量。 | [分发 Worker](apps/api/internal/application/clip/fanout_worker.go) |
| 读取 | 读者打开关注流时，合并收件箱和所关注大号的作品索引，按当前关注关系过滤。Redis 不可用时回源 MySQL。 | [关注流合并](apps/api/internal/application/feed/following.go) |

> **两个 Outbox 各存什么？** MySQL 里存等待投递的事件，解决发布后的消息恢复问题。Redis 里存作者的作品索引，供粉丝读关注流时拉取。

### 四种 Feed 的读取路径

| 场景 | 数据路径 |
| --- | --- |
| [最新](apps/api/internal/application/feed/service.go) | 按发布时间和 ID 翻页，页缓存配合 singleflight 合并并发回源，空结果短期缓存。 |
| [热门](apps/api/internal/application/feed/hot.go) | 合并最近 60 个 Redis 分钟桶的互动净变化。MySQL 兜底按累计互动和发布时间衰减计算，排名可能不同。 |
| [关注](apps/api/internal/application/feed/following.go) | 合并关注作者的推送与拉取结果，批量补齐卡片和计数。 |
| [推荐](apps/api/internal/application/feed/for_you.go) | 过滤近期曝光，用历史播放和完播构建兴趣向量。跳过整页缓存，卡片不足时最多再读一轮。 |

标题经 [N-gram 特征哈希](apps/api/internal/domain/embedding/hash_ngram.go) 生成 256 维向量。相似度依赖文本片段重合，对同义表达的识别能力有限。分页快照固定时间基准，互动计数仍会变化。

<a id="verify"></a>

## 性能实测

### 1000 并发下的最新流首页

在 Windows 本机 Docker 中，经 Nginx 匿名请求同一页 20 条作品，每轮发压 10 秒。两轮均无失败。只请求列表，不传输视频。

![同机 1000 并发下 QPS 提高 47.7%，P99 下降 18.4%](docs/screenshots/feed-metrics.svg)

| Nginx 入口 | QPS | P95 | P99 |
| --- | ---: | ---: | ---: |
| 基线 82e45b9 | 2,001.75 | 586.58 ms | 897.14 ms |
| 复用上游连接、合并同页读取 | 2,956.58 | 349.90 ms | 732.05 ms |

这组历史短测使用基础响应校验，未逐条核对预期作品 ID。吞吐提高约 48%，P99 降低约 18%，仍超过 700 ms。单机短测受预热和本机负载影响，不能据此估算线上容量。[查看分步对照、复测命令和稳定性测试方法](docs/feed-performance.md)

### 一小时稳定性测试

版本 `7bb258c` 在本机通过 Nginx 以 **60 QPS** 匿名读取最新流。60 分钟共 **216,000 次正式请求，零失败、零跳过**。各分钟 P99 最高 6.58 ms，数据库连接等待未增加。该轮单独测量固定速率下的列表读取，不含视频传输与混合读写。

[采样方法与内存变化](docs/feed-performance.md#一小时稳定性测试) · [逐分钟 CSV](docs/soak-2026-12-22.csv)

<details>
<summary>早期固定速率测试与复测条件</summary>


[为什么 593 次缓存未命中只查了 10 次列表？查看冷热对照、SQL 执行计划和监控自检](docs/latest-evidence.md)

**最新流固定首页** · Windows 本机 Docker · 预热后重复请求 `GET /api/feed?scene=latest&limit=20`

| 实际 QPS | 时长 | 成功/请求 | P95 | P99 |
| ---: | ---: | ---: | ---: | ---: |
| 60 | 15 秒 | 900/900 | 7.84 ms | 11.02 ms |
| 120 | 30 秒 | 3,600/3,600 | 11.48 ms | 23.52 ms |

120 QPS 档的 3,600 次请求中，页缓存命中 3,591 次。表中是客户端延迟，仅反映本地热点页短测。运行镜像未标记提交版本，无法据此判断版本间的性能变化。

[完整报告与 Prometheus 截图](docs/verification-2026-12-19.md)　·　[本地压测脚本](scripts/bench-feed.mjs)　·　[CI 记录](https://github.com/waiting2050/PulseFeed/actions/workflows/ci.yml)

</details>

<details>
<summary><strong>同一页同时收到 64 个请求，会触发多少次加载？</strong></summary>

| 同一批请求数 | 关闭缓存 | 冷缓存 + singleflight | 热缓存 |
| ---: | ---: | ---: | ---: |
| 1 | 1 | 1 | 0 |
| 16 | 16 | 1 | 0 |
| 64 | 64 | 1 | 0 |

表格统计每批平均调用 `Strategy.Load` 的次数。每档运行 20 批，同一进程、同一页，使用内存缓存替身，每次模拟读取等待 5 ms。冷缓存每批重置，热缓存预先填充。结果体现了合并回源的效果，不能换算为真实 SQL 次数或线上提速倍数。

在 `apps/api` 目录运行 [Go 基准](apps/api/internal/application/feed/burst_test.go)。

```bash
go test ./internal/application/feed -run '^$' -bench '^BenchmarkLatestBurst$' -benchtime=20x
```

</details>

<details>
<summary><strong>Grafana 实拍 · Feed 延迟、缓存命中率与服务健康</strong></summary>

![Grafana 本地实测面板](docs/screenshots/grafana.png)

截图来自另一次本地最新流并发测试（每页 10 条）。面板采用 5 分钟滑动窗口，服务端 P95、P99 由直方图估算。上方固定速率测试每页 20 条，记录客户端耗时，两组数据不能直接对比。

</details>

<details>
<summary>复现最新流短测（本地只读）</summary>

启动本地 API，确保「最新」里至少有一条已发布作品。用 Node.js 20+ 从仓库根目录运行：

```bash
node scripts/bench-feed.mjs --port=8090 --stages=60:15,120:30
```

如果宿主端口改成了 18090，就把参数换成 `--port=18090`。脚本只访问本机回环地址，报告实测 QPS、失败数、跳过数、P95/P99 和可读的指标增量。客户端跟不上目标速率时会列出跳过的请求，并停止升档。它不会清缓存、创建账号或修改作品。

</details>

<a id="setup"></a>

## 开发配置与独立演示

如需自定义配置，可从仓库根目录进入 `apps` 创建环境文件。已按默认配置启动的读者可跳过本节。

```bash
cd apps
test -f .env || cp .env.example .env
docker compose up -d --build --wait
```

<details>
<summary>Windows PowerShell 启动与端口冲突处理</summary>

```powershell
cd apps
if (!(Test-Path .env)) { Copy-Item .env.example .env }
docker compose up -d --build --wait
```

如果 Windows 拒绝绑定 8090，确认 18090 空闲后，可在同一个 PowerShell 窗口执行以下命令。容器间通信仍使用 8090。

```powershell
$env:API_PORT = "18090"
docker compose up -d --wait
Invoke-RestMethod http://localhost:18090/health
node ../scripts/seed-demo.mjs 18090
node ../scripts/seed-demo.mjs 18090 --check
```

用 Vite 单独开发前端时，在 `apps/web` 中设置 `$env:PULSEFEED_API = "http://127.0.0.1:18090"`，然后运行 `npm ci` 和 `npm run dev`。

</details>

| 默认服务 | 地址 |
| --- | --- |
| Web | [localhost:8088](http://localhost:8088) |
| API 健康检查 | [localhost:8090/health](http://localhost:8090/health) |
| RabbitMQ 管理台 | [localhost:15673](http://localhost:15673) |

<a id="demo"></a>

### 导入与核对演示内容

<details>
<summary>想在演示后只清掉示例数据？先用独立 Compose 项目启动</summary>

以下 PowerShell 命令从仓库根目录执行。先用 `docker compose ls -a` 和 `docker volume ls` 确认项目名 `pulsefeed-tour`、同名前缀卷和演示端口都未被使用。此项目只放示例数据。请在新窗口运行，避免修改日常开发配置。

```powershell
$env:MYSQL_PORT='23307'
$env:REDIS_PORT='26380'
$env:RABBITMQ_PORT='25673'
$env:RABBITMQ_UI_PORT='35673'
$env:WORKER_METRICS_PORT='29092'
$env:API_PORT='28090'
$env:WEB_PORT='28088'
docker compose -f apps/docker-compose.yml -p pulsefeed-tour up -d --build --wait
if ($LASTEXITCODE -ne 0) { throw '请先检查演示容器状态' }
Invoke-RestMethod http://127.0.0.1:28090/health -ErrorAction Stop
node scripts/seed-demo.mjs 28090
node scripts/seed-demo.mjs 28090 --check
```

打开 [独立演示站](http://localhost:28088)，用观众账号确认最新流有三条短片，关注流里有两位作者。重复执行导入命令应提示已导入。清理前检查项目里没有要保留的作品。以下命令会删除该独立项目的容器及其全部卷。不要对日常开发项目运行。

```powershell
docker compose -f apps/docker-compose.yml -p pulsefeed-tour down --volumes
if ($LASTEXITCODE -eq 0) { Remove-Item -LiteralPath .pulsefeed-demo-28090.json }
```

</details>

在本地开发环境启动 API 和 Worker 后，用 Node.js 20+ 从**仓库根目录**运行以下命令。它会通过 HTTP 写入 2 位作者、1 位观众、3 条原创短片、2 条关注、3 个赞和 1 条评论。

```bash
node scripts/seed-demo.mjs
```

| 晨光穿过山谷 | 月光下的星湖 | 暮色与远山 |
| --- | --- | --- |
| ![清晨](scripts/demo/dawn.jpg) | ![星夜](scripts/demo/moon.jpg) | ![夕阳](scripts/demo/dusk.jpg) |

使用终端输出的观众账号登录，打开「关注」，点开视频后上下滑动。切换到星夜作品的作者账号，可以查看互动消息。异步分发可能需要几秒，列表未更新时点「刷新」。

- 如果 API 在 18090 端口，运行 `node scripts/seed-demo.mjs 18090`。
- 随机密码和执行进度保存在仓库根目录的 `.pulsefeed-demo-<端口>.json`，已被 Git 忽略。请保密。保留文件并串行重跑可跳过已完成步骤。运行 `node scripts/seed-demo.mjs 18090 --check` 可只读核对三条作品、封面和视频（默认端口可省略）。检查使用 GET 请求，不校验关注关系或完整播放。若重建了数据库，请先移走对应的进度文件。
- 想逐个请求查看响应，可在 VS Code REST Client 打开 [feed.http](docs/feed.http)，修改端口后按顺序运行。只读示例覆盖最新流、游标翻页、详情、评论和热榜。

## 运维与自动化验证

<details>
<summary>只读盘点本地上传素材</summary>

在运行默认 Compose 服务的 `apps` 目录执行 `node ../scripts/audit-media.mjs`，使用与启动时相同的 Compose 项目和配置。脚本扫描视频、封面与头像的文件元数据，核对作品、用户资料和分片会话中的引用，包括已隐藏作品。无需读取媒体内容。

未被引用且修改已满 7 天的文件列为候选，报告给出数量、字节数和最多 20 条路径。两个数据源没有共享快照，草稿和外部引用也可能仍在使用文件。请人工核实，脚本不会删除文件。仅适用于小规模本地环境。

</details>

<details>
<summary>启动可选监控</summary>

在 `apps` 目录运行 `docker compose --profile monitoring up -d prometheus grafana`。Grafana 默认端口为 3000，Prometheus 为 19090。默认凭据仅供本地开发使用。通过 [抓取目标](http://localhost:19090/targets) 核对 API 和 Worker，在 [告警页](http://localhost:19090/alerts) 查看 [8 条告警规则](docs/feed-performance.md#告警排查)。外部通知需另配 Alertmanager 和接收渠道。

</details>

<details>
<summary>后端测试与前端构建</summary>

```bash
cd apps/api
go build ./...
go vet ./...
go test ./...
# 配置真实 MySQL / Redis / RabbitMQ 后运行集成测试：
go test -tags=integration ./test/integration -v -count=1
```

```bash
# 从仓库根目录进入前端
cd apps/web
npm ci
npm run test
npm run build
```

[CI 配置](.github/workflows/ci.yml) 对后端执行格式检查、构建、vet 和默认测试。Web 运行 Node 单测、演示脚本测试和生产构建。PR 与 main 还会用 Chrome 检查 320、390、768、1440 四种宽度的发现页。[媒体加载测试](docs/web-validation.md#卡片加载和播放首帧) 核对省流量与 2G 模式下点击前的视频请求数和点击后的播放首帧。运行产物 `discovery-previews` 包含界面截图和封面。

PR 与 main 的相关代码变动还会启动独立 MySQL、Redis、RabbitMQ，运行带 `integration` 标签的集成测试，并对 Feed、缓存、互动和 MQ 运行 `go test -race`。分支上的默认 Go 测试不包含这组验证。

</details>

<a id="engineering"></a>

## 技术问答与源码

[用 6 道练习复盘重试、播放顺序、联合游标和压测](docs/interaction-lab.md) · [固定数据集复测方法](docs/feed-performance.md)

| 问题 | 设计与取舍 | 验证 |
| --- | --- | --- |
| 同一热点页怎样减少 Redis 读取？ | [合并同版本、同摘要的并发读取](apps/api/internal/application/feed/service.go)，复制公开条目后再填登录用户状态。 | [冷缓存与真实 SQL](docs/latest-evidence.md) |
| 发布成功后，消息没发出去怎么办？ | [事务记录与重投](apps/api/internal/application/outbox/relay.go)保留恢复路径，消费者仍要处理重复投递。 | [消息故障演练](docs/deployment-validation.md) |
| 点赞后立刻取消，页面怎样保持一致？ | [每个作品和动作串行提交](apps/web/src/lib/actionQueue.js)，服务端确认后同步已缓存的频道。 | [浏览器和接口回归](docs/web-validation.md) |
| 看完详情为什么不能再记一次跳过？ | [播放事件](apps/web/src/lib/playEvents.js)关联请求与作品，[兴趣计算](apps/api/internal/application/recommendation/service.go)会降低跳过作品的权重。 | [连播与事件断言](apps/web/e2e/discover.cjs) |

## 已知限制与后续方向

- 目前是学习型复现项目，未承诺生产级吞吐量或高可用。
- 互动异步写入存在一致性窗口。[对账回归](docs/delivery-rehearsal.md#repair) 覆盖并发写入和读取失败，仍需验证长时间积压的恢复表现。
- 推荐是轻量文本向量基线，不是训练过的深度推荐模型。
- 媒体本地存储与多实例部署需要共享存储方案；K8s 清单未经集群级验证。
- 浏览器演练包含登录、播放、收藏和移动端发布。模拟接口测试覆盖评论分页、失败重试与草稿保护。[隔离 Compose 演练](.github/workflows/rehearse.yml) 还会在桌面与手机宽度下发表真实评论、回复并刷新核对。

## 详细文档

在仓库根目录运行 `node --test scripts/docs.test.mjs`，可离线检查 README 的本地文件、页内导航和接口清单。接口检查比对路由方法与路径，字段和鉴权仍需单独核对。

- [性能对照、长测与监控告警](docs/feed-performance.md)
- [部署验证与故障恢复](docs/deployment-validation.md)
- [优化优先级和验收记录](docs/optimization-plan.md)
- [前端体验与文档验收](docs/web-validation.md)
- [连点回退、断点续传与镜像回滚实录](docs/delivery-rehearsal.md)
- [架构与数据流](docs/architecture.md)
- [接口与端口](docs/routes-snapshot.md)
- [分片上传设计](docs/chunked-upload-design.md)
- [前端设计记录](docs/frontend-redesign.md)
- [完整工程参考](docs/engineering-reference.md)
