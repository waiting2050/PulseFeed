![PulseFeed · Go 短视频分发与推荐系统，桌面与移动端预览](docs/screenshots/cover.webp)

<p align="center">
  <a href="#design">分发架构</a>　·　<a href="#verify">性能实测</a>　·　<a href="#tour">产品演示</a>　·　<a href="#quickstart">本地启动</a>　·　<a href="docs/routes-snapshot.md">接口文档</a>
</p>

**PulseFeed** 用 Go 和 React 实现短视频发布、浏览与互动。后端采用模块化单体，Gin API 处理请求，Worker 异步分发视频、持久化互动并生成标题向量。项目参考 [GCFeed](https://github.com/LeoninCS/GCFeed)。

<a id="design"></a>

## 一条视频如何进入关注流

作者发布视频时，API 将作品和待投递事件写入同一个 MySQL 事务。提交后即可返回，粉丝数量决定 Worker 接下来要写多少份索引。

![Relay 将事务事件发到 RabbitMQ，Worker 为不足一万粉丝的作者写粉丝收件箱，达到一万时改写作者发件箱，读关注流时合并](docs/screenshots/fanout.svg)

| 环节 | 设计取舍 | 源码 |
| --- | --- | --- |
| 发布 | 进程在提交后退出，Relay 仍能找到待发事件。若消息已确认但状态更新失败，下轮可能重复投递。 | [事务写入](apps/api/internal/application/clip/service.go) · [Relay](apps/api/internal/application/outbox/relay.go) |
| 分发 | 粉丝少于 **1 万**时，按批写入每位粉丝的 Redis Inbox。达到阈值后只写作者的 Redis Outbox，减少发布时的写入量。 | [分发 Worker](apps/api/internal/application/clip/fanout_worker.go) |
| 读取 | 读者打开关注流时，合并收件箱和所关注大号的作品索引，按当前关注关系过滤。Redis 不可用时回源 MySQL。 | [关注流合并](apps/api/internal/application/feed/following.go) |

> **两个 Outbox 各存什么？** MySQL 里存等待投递的事件，解决发布后的消息恢复问题。Redis 里存作者的作品索引，供粉丝读关注流时拉取。

### 同一批视频，四种排序方式

| 场景 | 数据路径 |
| --- | --- |
| [最新](apps/api/internal/application/feed/service.go) | 按发布时间和 ID 翻页，页缓存配合 singleflight 合并并发回源，空结果短期缓存。 |
| [热门](apps/api/internal/application/feed/hot.go) | 合并最近 60 个 Redis 分钟桶的互动净变化。MySQL 兜底按累计互动和发布时间衰减计算，排名可能不同。 |
| [关注](apps/api/internal/application/feed/following.go) | 合并关注作者的推送与拉取结果，批量补齐卡片和计数。 |
| [推荐](apps/api/internal/application/feed/for_you.go) | 过滤近期曝光，用历史播放和完播构建兴趣向量。跳过整页缓存，卡片不足时最多再读一轮。 |

标题经 [N-gram 特征哈希](apps/api/internal/domain/embedding/hash_ngram.go) 生成 256 维向量。相似度依赖文本片段重合，对同义表达的识别能力有限。分页快照固定时间基准，互动计数仍会变化。

<a id="verify"></a>

## 性能实测

**最新流固定首页** · Windows 本机 Docker · 预热后重复请求 `GET /api/feed?scene=latest&limit=20`

| 实际 QPS | 时长 | 成功/请求 | P95 | P99 |
| ---: | ---: | ---: | ---: | ---: |
| 60 | 15 秒 | 900/900 | 7.84 ms | 11.02 ms |
| 120 | 30 秒 | 3,600/3,600 | 11.48 ms | 23.52 ms |

120 QPS 档的 3,600 次请求中，页缓存命中 3,591 次。表中是客户端延迟，仅反映本地热点页短测。运行镜像未标记提交版本，无法据此判断版本间的性能变化。

[完整报告与 Prometheus 截图](docs/verification-2026-12-19.md)　·　[本地压测脚本](scripts/bench-feed.mjs)　·　[CI 记录](https://github.com/waiting2050/PulseFeed/actions/workflows/ci.yml)

<details>
<summary>复现最新流短测（本地只读）</summary>

启动本地 API，确保「最新」里至少有一条已发布作品。用 Node.js 20+ 从仓库根目录运行：

```bash
node scripts/bench-feed.mjs --port=8090 --stages=60:15,120:30
```

如果宿主端口改成了 18090，就把参数换成 `--port=18090`。脚本只访问本机回环地址，报告实测 QPS、失败数、跳过数、P95/P99 和可读的指标增量。客户端跟不上目标速率时会列出跳过的请求，并停止升档。它不会清缓存、创建账号或修改作品。

</details>

<a id="tour"></a>

## 产品演示

![从发现页进入作品、切换视频并查看热榜](docs/screenshots/tour.gif)

<details>
<summary><strong>发现页、播放详情、移动端与登录页</strong></summary>

![发现页](docs/screenshots/discover.png)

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

**用两个账号体验关注流**

1. 用一个本地测试账号上传并发布一段短视频，在「最新」确认能播放。
2. 换第二个测试账号关注作者，再刷新「关注」。点赞或评论后可以切回作者看消息。
3. 想直接看效果、不想先上传，回到[界面演示](#tour)看已有录屏。

<details>
<summary>启动可选监控</summary>

在 `apps` 目录运行 `docker compose --profile monitoring up -d prometheus grafana`。Grafana 默认端口为 3000，Prometheus 为 19090。默认凭据仅供本地开发使用。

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

CI 对后端执行 build/vet/test，对前端执行构建。前端 Feed 进度缓存另有 Node 内置测试。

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
