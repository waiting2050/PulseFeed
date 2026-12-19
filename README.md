<p align="center">
  <img src="docs/screenshots/pulsefeed.svg" alt="PulseFeed · Go 短视频内容分发与推荐系统" width="740">
</p>

<p align="center"><strong>一个视频发布后，怎么可靠地送到关注者手里？</strong></p>

<p align="center">
  <a href="#tour">看演示</a> · <a href="#design">看发布与分发</a> · <a href="#quickstart">本地启动</a> · <a href="docs/verification-2026-12-19.md">看实测</a>
</p>

<p align="center">
  <a href="https://github.com/waiting2050/PulseFeed/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/waiting2050/PulseFeed/actions/workflows/ci.yml/badge.svg"></a>
  <img alt="Go 1.22" src="https://img.shields.io/badge/Go-1.22-087F96?logo=go&amp;logoColor=white">
  <img alt="React 18" src="https://img.shields.io/badge/React-18-242833?logo=react">
</p>

**PulseFeed** 是一个用 Go 和 React 实现的短视频平台。Gin API 处理请求，Worker 负责异步分发和互动落库，MySQL、Redis 和 RabbitMQ 分别承担数据存储、读缓存和消息投递。项目参考 [GCFeed](https://github.com/LeoninCS/GCFeed)。

<a id="tour"></a>

![PulseFeed 发现页：最新、热门、关注、推荐](docs/screenshots/discover.png)

| 要解决的问题 | PulseFeed 的做法 |
| --- | --- |
| 发布写库成功，进程却在发消息前退出 | 作品和 Outbox 事件同事务提交，Relay 之后补发；[查看可靠投递](apps/api/internal/application/outbox/relay.go)。 |
| 一个大号发布，不能给大量粉丝逐个写缓存 | 普通作者走推，大号走拉；[查看关注流](apps/api/internal/application/feed/following.go)。 |
| 同一页缓存失效，瞬间涌来一批请求 | 单个 API 实例内用 singleflight 合并同一页的回源；[查看共享加载](apps/api/internal/application/feed/service.go)。 |

<details>
<summary><strong>播放界面演示 · 查看作品详情、移动端与登录页</strong></summary>

![从发现页进入作品、切换视频并查看热榜](docs/screenshots/tour.gif)

点击标题打开详情。在已加载的作品之间用 ↑ / ↓ 切换，或在桌面端视频区域滚动。焦点位于详情面板时可按空格播放或暂停，按 Esc 返回列表。

![作品详情与评论](docs/screenshots/viewer.png)

<p align="center">
  <img src="docs/screenshots/access.png" width="74%" alt="桌面端登录页">
  <img src="docs/screenshots/mobile.png" width="22%" alt="移动端发现页与底部导航">
</p>

</details>

<details>
<summary><strong>查看发布工作台、个人主页和消息中心</strong></summary>

在发布页拖入视频即可本地预览，确认标题、简介与封面后再上传。发布成功后可直接进入“我的作品”，无需等待首页缓存刷新。

![发布工作台与本地视频预览](docs/screenshots/studio.png)

<p align="center">
  <img src="docs/screenshots/mine-sm.png" width="34%" alt="手机端个人主页和新发布的作品">
  <img src="docs/screenshots/activity-sm.png" width="34%" alt="手机端点赞与关注通知">
</p>

消息支持按未读状态和类型筛选已加载的记录，也可继续加载更早的消息。

</details>

<sub>界面取自本地 React 应用。发现页和浏览演示使用本地作品与模拟登录状态。发布、个人主页、点赞和关注通知来自本地测试账号的真实操作。</sub>

<a id="design"></a>

## 从发布到关注流

```mermaid
flowchart TD
    A["用户发布视频"] --> B["API：同事务保存作品和 Outbox 事件"]
    B --> C["Relay：向 RabbitMQ 投递并等待确认"]
    C --> D["分发 Worker"]
    D -->|"普通作者：推"| E["写粉丝 Inbox"]
    D -->|"大号：拉"| F["写作者 Outbox"]
    E --> G["读关注流：按当前关注关系合并、排序和去重"]
    F --> G
    G --> H["批量补齐作品和互动信息；候选不足查 MySQL"]
```

**两种 Outbox 别混：** MySQL Outbox 存待投递事件；Redis 作者 Outbox 存大号的视频索引。推拉结合降低大号发布时的写入量，代价是读关注流时要合并和过滤。推荐流则是另一条链路：按热度、兴趣、新鲜度排序，为展示调整作者顺序，翻页游标仍沿用原排序边界。详见[架构与数据流](docs/architecture.md)。

<details>
<summary>四种 Feed 分别怎么读？</summary>

| 场景 | 数据路径 |
| --- | --- |
| [最新](apps/api/internal/application/feed/service.go) | 按发布时间和 ID 翻页，页缓存配合 singleflight 合并并发回源，空结果短期缓存。 |
| [热门](apps/api/internal/application/feed/hot.go) | 合并最近 60 个 Redis 分钟桶的互动净变化。MySQL 兜底按累计互动和发布时间衰减计算，排名可能不同。 |
| [关注](apps/api/internal/application/feed/following.go) | 合并关注作者的推送与拉取结果，批量补齐卡片和计数。 |
| [推荐](apps/api/internal/application/feed/for_you.go) | 过滤近期曝光，用历史播放和完播构建兴趣向量。跳过整页缓存，卡片不足时最多再读一轮。 |

标题经 [N-gram 特征哈希](apps/api/internal/domain/embedding/hash_ngram.go) 生成 256 维向量。相似度依赖文本片段重合，对同义表达的识别能力有限。分页快照固定时间基准，互动计数仍会变化。

</details>

<a id="quickstart"></a>

## 本地启动

安装 Docker 和 Docker Compose，在仓库根目录运行。若已有 `.env`，请保留现有配置。

```bash
cd apps
test -f .env || cp .env.example .env
docker compose up -d --build
```

<details>
<summary>Windows PowerShell 启动与端口冲突处理</summary>

```powershell
cd apps
if (!(Test-Path .env)) { Copy-Item .env.example .env }
docker compose up -d --build
```

如果 Windows 拒绝绑定 8090，确认 18090 空闲后，可在同一个 PowerShell 窗口执行以下命令。容器间通信仍使用 8090。

```powershell
$env:API_PORT = "18090"
docker compose up -d
Invoke-RestMethod http://localhost:18090/health
```

用 Vite 单独开发前端时，在 `apps/web` 中设置 `$env:PULSEFEED_API = "http://127.0.0.1:18090"`，然后运行 `npm ci` 和 `npm run dev`。

</details>

| 默认服务 | 地址 |
| --- | --- |
| Web | [localhost:8088](http://localhost:8088) |
| API 健康检查 | [localhost:8090/health](http://localhost:8090/health) |
| RabbitMQ 管理台 | [localhost:15673](http://localhost:15673) |

**启动后的演示路线：**

1. 用一个本地测试账号上传并发布一段短视频，在「最新」确认能播放。
2. 换第二个测试账号关注作者，再刷新「关注」。点赞或评论后可以切回作者看消息。
3. 想直接看效果、不想先上传，回到[界面演示](#tour)看已有录屏。

<details>
<summary>启动可选监控</summary>

在 `apps` 目录运行 `docker compose --profile monitoring up -d prometheus grafana`。Grafana 默认端口为 3000，Prometheus 为 19090。默认凭据仅供本地开发使用。

</details>

<a id="verify"></a>

## 测试与开发

[验证报告与监控图](docs/verification-2026-12-19.md)记录了真实依赖集成测试和本机 HTTP 短测。最新流热点页在 **120 QPS、30 秒**内成功 3,600/3,600 次，客户端 P95 为 11.48 ms。它不是整站容量或线上指标。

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

CI 对后端执行 build/vet/test，对前端执行构建。前端 Feed 进度缓存另有 Node 内置测试。

<details>
<summary>复现最新流短测（本地只读）</summary>

启动本地 API，确保「最新」里至少有一条已发布作品。用 Node.js 20+ 从仓库根目录运行：

```bash
node scripts/bench-feed.mjs --port=8090 --stages=60:15,120:30
```

如果宿主端口改成了 18090，就把参数换成 `--port=18090`。脚本只访问本机回环地址，报告实测 QPS、失败数、跳过数、P95/P99 和可读的指标增量。客户端跟不上目标速率时会列出跳过的请求，并停止升档。它不会清缓存、创建账号或修改作品。

</details>

## 已知限制与后续方向

- 目前是学习型复现项目，未承诺生产级吞吐量或高可用。
- Redis 与数据库异步写入仍存在一致性窗口，需要更完整的故障恢复和对账验证。
- 推荐是轻量文本向量基线，不是训练过的深度推荐模型。
- 媒体本地存储与多实例部署需要共享存储方案；K8s 清单未经集群级验证。
- 前端尚需补全端到端测试。

## 详细文档

- [架构与数据流](docs/architecture.md)
- [接口与端口](docs/routes-snapshot.md)
- [分片上传设计](docs/chunked-upload-design.md)
- [前端设计记录](docs/frontend-redesign.md)
- [完整工程参考](docs/engineering-reference.md)
