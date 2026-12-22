<div align="center">

<img src="docs/screenshots/pulsefeed.svg" width="76" alt="PulseFeed">

# PulseFeed

**Go 驱动的短视频 Feed 系统**

围绕可靠消息投递、推拉结合分发与个性化内容流展开的后端实践。

[产品演示](docs/screenshots/tour.gif) · [架构与设计](docs/project-guide.md) · [API 文档](docs/routes-snapshot.md)

</div>

<p align="center">
  <img src="docs/screenshots/feed-1440.jpg" alt="PulseFeed 产品界面" width="100%">
</p>

## 为什么做这个项目

PulseFeed 不只是一个视频 CRUD 应用。我把重点放在短视频产品背后的几个后端问题：作品发布后如何可靠地进入消息队列、关注流如何应对大作者、热点读取如何减少重复回源，以及异步互动如何保证幂等。

**项目结构：模块化单体 + 独立 Worker**，使用 MySQL、Redis 和 RabbitMQ 协作；当前没有拆分微服务。

## 核心设计

**可靠发布 — Outbox + Publisher Confirm**

作品数据与 Outbox 事件在同一个 MySQL 事务中提交。Relay 负责投递 RabbitMQ，收到 broker confirm 后才标记事件完成。进程中断后，未确认事件可以重新投递。

[查看 Relay 源码](apps/api/internal/application/outbox/relay.go)

**推拉结合 — Inbox + Outbox**

普通作者发布时，将作品分发到粉丝 Inbox；大作者只更新自己的 Outbox，关注流读取时再合并。用额外的读取聚合成本，换取大作者发布时更可控的写入压力。

[查看分发 Worker](apps/api/internal/application/clip/fanout_worker.go)

**热点回源 — Cache + singleflight**

Feed 页缓存配合进程内 singleflight，合并同一实例内的并发回源；用户相关状态独立组装，避免个性化数据污染共享缓存。

[查看 Feed 服务](apps/api/internal/application/feed/service.go)

**异步互动 — 幂等与最终一致性**

互动请求快速响应，后台 Worker 负责异步持久化；通过状态判断、唯一约束和幂等处理应对重复请求与消息重放。

[查看工程手册中的恢复设计](docs/project-guide.md#故障恢复与请求重放)

## 一条请求如何进入关注流

<p align="center">
  <img src="docs/screenshots/following-path.svg" alt="作品发布、消息投递、异步分发与关注流读取流程" width="100%">
</p>

1. API 在事务中写入作品和 Outbox 事件。
2. Relay 投递事件到 RabbitMQ，并等待 publisher confirm。
3. Worker 消费事件：普通作者写入粉丝 Inbox，大作者更新作者 Outbox。
4. Feed 读取 Inbox 与已关注大作者的 Outbox，合并排序、去重并补齐作品卡片。

## 产品功能

- 视频浏览、播放与跨页连续播放
- 最新、热门、关注与推荐 Feed
- 搜索、点赞、收藏与个人主页
- 视频上传与后台异步处理
- Prometheus 指标与 Grafana 监控

<p align="center">
  <a href="docs/screenshots/tour.gif">观看完整产品演示 GIF</a>
</p>

## 工程验证

项目包含 Go 单元测试、真实 MySQL / Redis / RabbitMQ 集成测试、竞态检测、Web 测试与构建，以及 Docker Compose 镜像构建。

曾完成一小时固定速率读取测试：**60 QPS、216,000 次请求、零失败**。这是本机指定场景下的测试结果，不代表线上容量。其他并发测试和测试边界见[性能报告](docs/feed-performance.md)。

## 本地运行

需要 Docker Compose 和 Node.js 20+。在仓库根目录执行：

```bash
docker compose -f apps/docker-compose.yml up -d --build --wait
node scripts/seed-demo.mjs
```

打开 [http://localhost:8088](http://localhost:8088)，使用初始化命令输出的观众账号登录。

只想先体验界面，可以打开[离线演示页](scripts/demo/index.html)。离线演示使用模拟数据，不连接后端。

## 技术栈

**后端**：Go、Gin、GORM  
**数据与消息**：MySQL、Redis、RabbitMQ  
**前端**：React、TypeScript  
**工程与观测**：Docker Compose、GitHub Actions、Prometheus、Grafana

## 深入了解

- [项目工程手册](docs/project-guide.md) — 架构、业务流程、设计取舍与已知限制
- [系统架构说明](docs/architecture.md) — 模块边界与依赖关系
- [本地启动指南](docs/local-setup.md) — 环境配置与演示数据
- [API 路由清单](docs/routes-snapshot.md) — 接口与请求示例
- [性能与监控报告](docs/feed-performance.md) — 测试方法、数据与告警排查

---

<div align="center">
  <sub>PulseFeed · Go / Feed / Reliable Messaging</sub>
</div>
