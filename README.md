# PulseFeed

<p align="center">
  <strong>从视频发布、异步分发到个性化推荐的短视频 Feed 系统</strong>
  <br/>
  Go · Gin · MySQL · Redis · RabbitMQ · React · Docker Compose
  <br/><br/>
  <a href="docs/screenshots/tour.gif"><img src="docs/screenshots/discovery-cover.jpg" alt="PulseFeed 产品操作演示封面" width="92%"></a>
  <br/>
  <a href="docs/screenshots/tour.gif"><strong>▶ 观看 10 秒操作演示</strong></a>
  · <a href="docs/project-guide.md#tour">完整功能导览</a>
  · <a href="docs/routes-snapshot.md">API 清单</a>
</p>

PulseFeed 是一个以 Go 为核心的短视频 Feed 项目。它覆盖作品发布、关注流分发、互动、搜索和推荐等主要链路，并通过独立 Worker 处理耗时的异步任务。项目重点不是功能数量，而是**消息可靠投递、推拉结合分发、缓存回源和可复现的工程验证**。

## 项目亮点

| 关注点 | 实现方式 | 可以继续阅读 |
| --- | --- | --- |
| 异步发布 | MySQL 事务写入作品与 Outbox；Relay 等待 RabbitMQ publisher confirm 后标记成功 | [Relay](apps/api/internal/application/outbox/relay.go) · [故障演练](docs/deployment-validation.md) |
| 推拉结合关注流 | 普通作者写粉丝 Inbox；达到 10,000 粉丝阈值后写作者 Outbox，读时合并 | [分发 Worker](apps/api/internal/application/clip/fanout_worker.go) · [关注流读取](apps/api/internal/application/feed/following.go) |
| 重复投递安全 | 稳定事件 ID、缓存 ZADD/upsert 等幂等写路径；确认与落库之间仍允许重复投递 | [工程手册](docs/project-guide.md#recovery) |
| 热点回源 | 页缓存与进程内 singleflight 合并同页并发读取，个性化互动状态单独组装 | [Feed 服务](apps/api/internal/application/feed/service.go) |
| 可观测性 | Prometheus 指标、Grafana 面板及告警规则，覆盖 API、Worker、缓存和数据库连接池 | [监控与告警](docs/feed-performance.md#告警排查) |

## 核心链路：发布如何进入关注流

<p align="center">
  <img src="docs/screenshots/following-path.svg" alt="发布事件经 Outbox、Relay、RabbitMQ 和 Worker，最终写入粉丝 Inbox 或作者 Outbox" width="96%">
</p>

1. API 在同一个 MySQL 事务中写入作品和待投递事件，事务提交后即可响应。
2. Outbox Relay 轮询待投递事件，向 RabbitMQ 发布并等待 broker confirm。
3. Worker 消费事件：普通作者按批写入粉丝 Inbox；大作者只更新自己的 Outbox。
4. 读关注流时，合并 Inbox 与已关注大作者的 Outbox，排序去重，再补齐作品卡片和互动计数。

**设计取舍：** 推模型降低普通作者的读取成本；拉模型避免大作者发布时产生大量粉丝写入。代价是关注流读取需要合并多个来源。10,000 粉丝是当前实现中的分流阈值，不是普适的行业常数。

## 功能与实现边界

| 模块 | 当前实现 |
| --- | --- |
| 信息流 | 最新、热门、关注、推荐四种读取场景 |
| 推荐 | 近期曝光过滤；标题 N-gram 特征哈希向量与播放、完播行为构建兴趣信号 |
| 互动 | 点赞、收藏等状态变更，包含请求回执与重放处理 |
| 媒体 | 视频上传、分片处理、封面截取与播放体验 |
| 工程能力 | Go API 与 Worker、Docker Compose、CI、Prometheus / Grafana |

推荐使用标题文本向量和播放行为，语义理解能力有限；互动异步落库存在短暂延迟；多实例部署仍需为媒体文件提供共享存储。更多流程、接口和限制见[工程手册](docs/project-guide.md)。

## 性能与验证

以下结果来自不同测试，**测试范围不可互相替代**：

| 验证 | 结果 | 适用范围 |
| --- | --- | --- |
| 一小时稳定性 | 60 QPS，216,000 次请求，零失败、零跳过；逐分钟 P99 最大值 6.58 ms | 本机固定速率读取最新流首页，不含视频传输和混合写入 |
| 同页冷缓存回源 | 10 批 × 64 并发；关闭页缓存执行 640 次列表查询，冷缓存每批共 10 次 | 集成测试中的应用服务与真实 MySQL / Redis；不能单独归因于 singleflight |
| 1,000 并发短测 | Nginx 入口吞吐量约 2,002 → 2,957 QPS；P99 约 897 → 732 ms | 本机 10 秒列表读取短测；高并发尾延迟仍偏高 |

- [一小时逐分钟数据](docs/soak-2026-12-22.csv)
- [回源次数、SQL 执行计划与缓存对照](docs/latest-evidence.md)
- [短时压测方法、对照数据与局限](docs/feed-performance.md)
- [部署与故障恢复验收](docs/deployment-validation.md)

**如何解读：** 一小时测试说明固定 60 QPS 下服务能够持续完成列表读取，不代表线上容量。1,000 并发短测仍有较高 P99，是后续需要继续验证的瓶颈，不应把吞吐提升误写成高并发延迟问题已经解决。

## 本地运行

需要 Docker Compose 和 Node.js 20+。在仓库根目录执行：

```sh
docker compose -f apps/docker-compose.yml up -d --build --wait
node scripts/seed-demo.mjs
node scripts/seed-demo.mjs --check
```

打开 [http://localhost:8088](http://localhost:8088)，使用初始化命令输出的观众账号和本地 `.pulsefeed-demo-8090.json` 中的密码登录。

只想快速体验界面：解压仓库后打开 [离线演示页](scripts/demo/index.html)。离线版使用模拟数据，刷新后重置，不连接后端。

- [完整环境配置](docs/local-setup.md)
- [项目工程手册](docs/project-guide.md)
- [CI 工作流](.github/workflows/ci.yml)

## 项目来源

本项目参考 [GCFeed](https://github.com/LeoninCS/GCFeed/tree/2e08ea17568e20877071080781e1b044552aee92)。PulseFeed 在互动回执、跨页连播、分发链路和性能验证等方面继续实现与验证，具体差异见[源码对照说明](docs/project-guide.md#changes)。
