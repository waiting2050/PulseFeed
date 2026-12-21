<p align="center">
  <img src="docs/screenshots/pulsefeed.svg" alt="PulseFeed · Go 短视频内容分发与推荐系统" width="100%">
</p>

<p align="center">
  <strong>一个视频发布后，如何送到关注者手里，又如何被更多人发现？</strong>
</p>

<p align="center">
  <a href="#quickstart">本地启动</a> ·
  <a href="#tour">界面预览</a> ·
  <a href="#design">核心设计</a> ·
  <a href="#verify">测试与验证</a> ·
  <a href="docs/architecture.md">架构文档</a>
</p>

<p align="center">
  <a href="https://github.com/waiting2050/PulseFeed/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/waiting2050/PulseFeed/actions/workflows/ci.yml/badge.svg"></a>
  <img alt="Go" src="https://img.shields.io/badge/Go-1.22-087F96?logo=go&amp;logoColor=white">
  <img alt="React" src="https://img.shields.io/badge/React-18-242833?logo=react">
  <img alt="MySQL" src="https://img.shields.io/badge/MySQL-8.4-326584?logo=mysql&amp;logoColor=white">
  <img alt="Redis" src="https://img.shields.io/badge/Redis-7.4-B4323A?logo=redis&amp;logoColor=white">
  <img alt="RabbitMQ" src="https://img.shields.io/badge/RabbitMQ-3.13-C2500D?logo=rabbitmq&amp;logoColor=white">
</p>

PulseFeed 是用 Go 和 React 实现的短视频平台，参考 [GCFeed](https://github.com/LeoninCS/GCFeed) 进行学习型复现与工程实践。后端采用模块化单体，API 处理请求，Worker 异步分发作品、持久化互动并生成标题向量。

<a id="tour"></a>

![发现页，包含最新、热门、关注和推荐四种内容流](docs/screenshots/discover.png)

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

## 从发布到推荐

```mermaid
flowchart TD
    Web["React · Nginx"] --> API["Gin API"]
    API -->|作品与 Outbox 同事务写入| DB[("MySQL")]
    API -->|缓存与互动计数| Redis[("Redis")]
    API -->|互动事件| MQ["RabbitMQ"]
    subgraph Worker["Go Worker"]
        Relay["Outbox Relay"]
        Consumers["分发、互动与向量消费者"]
    end
    DB -->|读取待投递事件| Relay
    Relay -->|发布并等待确认| MQ
    MQ --> Consumers
    Consumers -->|落库| DB
    Consumers -->|更新关注流| Redis
```

### 三条值得跟读的链路

| 场景 | 关键决策与代价 | 源码入口 |
| --- | --- | --- |
| 发布后进程中断 | 作品与 Outbox 一起提交，Relay 等待发布确认。重投可能带来重复消息，消费者需要幂等。 | [Relay](apps/api/internal/application/outbox/relay.go) · [集成测试](apps/api/test/integration/outbox_integration_test.go) |
| 大量粉丝关注同一作者 | 普通作者推送到粉丝收件箱，大 V 写作者发件箱。减少发布时的写入量，读取时需要合并、过滤和补读。 | [分发](apps/api/internal/application/clip/fanout_worker.go) · [关注流](apps/api/internal/application/feed/following.go) |
| 个性化排序与翻页 | 热度、兴趣、新鲜度按 70% / 20% / 10% 加权。先截页再按作者轮流展示，游标沿用重排前的排序边界。 | [打分](apps/api/internal/domain/recommendation/entity.go) · [分页](apps/api/internal/application/recommendation/service.go) |

<details>
<summary>四种 Feed 分别怎么读？</summary>

| 场景 | 数据路径 |
| --- | --- |
| [最新](apps/api/internal/application/feed/service.go) | 按发布时间和 ID 翻页，页缓存配合 singleflight 合并并发回源，空结果短期缓存。 |
| [热门](apps/api/internal/application/feed/hot.go) | 合并最近 60 个 Redis 分钟桶的互动净变化。MySQL 兜底按累计互动和发布时间衰减计算，排名可能不同。 |
| [关注](apps/api/internal/application/feed/following.go) | 合并关注作者的推送与拉取结果，批量补齐卡片和计数。 |
| [推荐](apps/api/internal/application/feed/for_you.go) | 过滤近期曝光，用历史播放和完播构建兴趣向量。跳过整页缓存，卡片不足时最多再读一轮。 |

标题经 [N-gram 特征哈希](apps/api/internal/domain/embedding/hash_ngram.go) 生成 256 维向量。相似度依赖文本片段重合，对同义表达的识别能力有限。推荐首屏在 Redis 中按用户保存候选排序 10 分钟，续页仍读取最新互动计数。快照过期后需从首屏重新加载。首屏写入失败时退回动态排序，翻页可能重复。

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

首次使用可注册账号，上传并发布一条作品，再从“最新”进入详情。用第二个账号关注作者、点赞或评论，观察关注流和消息变化。

<details>
<summary>启动可选监控</summary>

在 `apps` 目录运行 `docker compose --profile monitoring up -d prometheus grafana`。Grafana 默认端口为 3000，Prometheus 为 19090。默认凭据仅供本地开发使用。

</details>

<a id="verify"></a>

## 测试与开发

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

CI 包含 Go 构建、静态检查、单元测试、竞态检测、隔离服务集成测试，以及 Web 单元测试、构建和 Playwright 回归。浏览器测试在 apps/web 运行 `npx playwright install chromium` 和 `npm run test:e2e`。

## 已知限制与后续方向

- 目前是学习型复现项目，未承诺生产级吞吐量或高可用。
- Redis 与数据库异步写入仍存在一致性窗口，需要更完整的故障恢复和对账验证。
- 推荐是轻量文本向量基线，不是训练过的深度推荐模型。
- 媒体本地存储与多实例部署需要共享存储方案；K8s 清单未经集群级验证。
- 前端尚需补全端到端测试。

## 详细文档

- [优化清单、修复范围与验收记录](docs/optimization-plan.md)
- [架构与数据流](docs/architecture.md)
- [接口与端口](docs/routes-snapshot.md)
- [分片上传设计](docs/chunked-upload-design.md)
- [前端设计记录](docs/frontend-redesign.md)
- [完整工程参考](docs/engineering-reference.md)
