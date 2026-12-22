[![PulseFeed · Go 短视频分发与推荐系统](docs/screenshots/discovery-cover.jpg)](#tour)

<p align="center">
  <a href="https://github.com/waiting2050/PulseFeed/actions/workflows/ci.yml"><img alt="CI 构建状态" src="https://github.com/waiting2050/PulseFeed/actions/workflows/ci.yml/badge.svg?branch=main"></a>
</p>

<p align="center">
  <strong>一套从作品发布、异步分发到个性化 Feed 的完整短视频系统。</strong><br>
  Go · Gin · MySQL · Redis · RabbitMQ · React
</p>

<p align="center">
  <a href="#tour"><strong>产品演示</strong></a>　·　
  <a href="#design">系统架构</a>　·　
  <a href="#verify">性能实测</a>　·　
  <a href="#quickstart">快速启动</a>　·　
  <a href="#docs">文档</a>
</p>

<a id="tour"></a>

## 产品一览

<p align="center">
  <a href="docs/screenshots/feed-1440.jpg"><img width="74%" src="docs/screenshots/feed-1440.jpg" alt="PulseFeed 桌面端发现页"></a>
  <a href="docs/screenshots/feed-390.jpg"><img width="21.4%" src="docs/screenshots/feed-390.jpg" alt="PulseFeed 移动端发现页"></a>
</p>
<p align="center">
  <sub>桌面与移动端 · 实际前端截图，使用演示视频与账号</sub>
</p>

<p align="center">
  <a href="docs/screenshots/tour.gif"><strong>观看 10 秒操作演示 ↗</strong></a>　·　
  <a href="#quickstart">启动完整应用 ↗</a>
</p>

- **发现与播放**：最新、热门、关注、推荐四种 Feed；支持连播、倍速和沉浸观看。
- **互动与个人空间**：点赞、评论、收藏、关注、搜索以及观看历史。
- **创作与发布**：视频上传、封面截帧、分片续传，发布后异步完成分发。

<details>
<summary>更多界面：播放、搜索、个人主页与发布工作台</summary>

![桌面端播放器与评论面板](docs/screenshots/watch-1440.jpg)

<p align="center">
  <a href="docs/screenshots/search-390.jpg"><img width="29%" src="docs/screenshots/search-390.jpg" alt="移动端搜索"></a>
  <a href="docs/screenshots/watch-390.jpg"><img width="29%" src="docs/screenshots/watch-390.jpg" alt="移动端播放详情"></a>
  <a href="docs/screenshots/library-390.jpg"><img width="29%" src="docs/screenshots/library-390.jpg" alt="移动端个人主页"></a>
</p>

![发布工作台与封面截帧](docs/screenshots/publish-frame.jpg)

[完整产品导览](docs/project-guide.md#tour) · [前端验收](docs/web-validation.md)

</details>

<a id="design"></a>

## 核心架构

采用模块化单体与独立 Worker：Gin API 负责在线请求，Worker 负责消息消费、Feed 分发与互动持久化。应用层编排业务，领域层定义规则，基础设施层负责 MySQL、Redis 和 RabbitMQ 的具体实现。

### 一条视频如何进入关注流

![发布、事务 Outbox、RabbitMQ、推拉分发与关注流合并](docs/screenshots/fanout.svg)

发布事务提交后，Relay 将待发事件可靠投递；Worker 按作者粉丝数量选择推送或拉取。普通作者写粉丝 Inbox，大作者写作者 Outbox，关注流读取时合并、排序、去重并补齐卡片。默认分流阈值为 10,000 粉丝。

### 关键设计

| 工程问题 | PulseFeed 的实现 |
| :--- | :--- |
| 发布成功，消息发出前进程退出 | **事务 Outbox + Publisher Confirm**：作品与待投递事件同事务写入，Relay 可继续投递。[源码](apps/api/internal/application/outbox/relay.go) |
| 大作者发布产生大量写入 | **推拉结合**：普通作者推送至粉丝收件箱，大作者仅更新自己的作品索引，减少写放大。[源码](apps/api/internal/application/clip/fanout_worker.go) |
| 热点页同时失效 | **页缓存 + singleflight**：同进程合并并发回源，公开卡片与用户互动状态独立组装。[源码](apps/api/internal/application/feed/service.go) |
| 互动超时后重试、重复投递 | **动作状态与幂等回执**：重复请求不再次执行，已提交但缺少响应的请求可重建回执。[恢复设计](docs/project-guide.md#recovery) |

<details>
<summary>展开系统全景与四种 Feed 策略</summary>

```mermaid
flowchart LR
  web["React Web"] --> api["Gin API"]
  api --> db[("MySQL")]
  api --> cache[("Redis")]
  api --> mq["RabbitMQ"]
  db --> relay["Outbox Relay"]
  relay --> mq
  mq --> worker["Go Worker"]
  worker --> cache
  worker --> db
  prom["Prometheus"] -.-> api
  prom -.-> worker
  grafana["Grafana"] --> prom
```

| Feed | 数据组织 |
| :--- | :--- |
| 最新 | 联合游标分页，页缓存与并发回源合并 |
| 热门 | Redis 分钟桶聚合互动热度 |
| 关注 | 粉丝 Inbox + 大作者 Outbox 合并读取 |
| 推荐 | 兴趣与热度加权、曝光过滤和作者交错 |

[架构说明](docs/architecture.md) · [关键路径与源码](docs/project-guide.md#design)

</details>

<a id="verify"></a>

## 性能与工程验证

### 并发读取优化

![本机 1000 并发对比，吞吐增加 47.7%，P99 降低 18.4%](docs/screenshots/feed-metrics.svg)

| 测试 | 基线 | 优化后 |
| :--- | ---: | ---: |
| HTTP 吞吐 | 2,001.75 QPS | **2,956.58 QPS** |
| P95 | 586.58 ms | **349.90 ms** |
| P99 | 897.14 ms | **732.05 ms** |

<sub>Windows 本机 Docker，经 Nginx 对固定匿名 Latest 首页发压 10 秒、1,000 并发、每页 20 条；优化后仍有较高尾延迟。不是线上容量结论，不含视频传输。</sub>

### 稳定性与缓存回源

- **216,000 次请求，零失败、零跳过。** 固定 60 QPS 连续读取一小时，各分钟 P99 最高 6.58 ms。
- **640 → 10 次列表 SQL 查询。** 本地 MySQL / Redis 冷缓存对照，10 批 × 64 并发；每批独立缓存键，缓存回填与并发合并共同发挥作用。

以上为不同条件下的独立实验。[性能报告与原始数据](docs/feed-performance.md) · [冷缓存对照与 SQL 执行计划](docs/latest-evidence.md)

<details>
<summary>查看监控面板与自动化验收</summary>

![Prometheus / Grafana 本地监控面板](docs/screenshots/grafana.png)

CI 覆盖 Go 构建、单元测试和 vet，真实 MySQL / Redis / RabbitMQ 集成测试、关键模块 race 检查、前端生产构建、Chrome 多尺寸回归与 Docker Compose 镜像构建。Prometheus 和 Grafana 提供 Feed 延迟、缓存命中、连接池及服务健康指标。

[CI 工作流](.github/workflows/ci.yml) · [部署与故障恢复](docs/deployment-validation.md) · [工程验证记录](docs/verification-2026-12-19.md)

</details>

<a id="quickstart"></a>

## 快速开始

**只想体验界面？** 下载仓库 ZIP，解压后打开 `scripts/demo/index.html`。离线演示使用模拟数据，不连接真实后端，刷新后重置。[演示页源码](scripts/demo/index.html)

**运行完整应用：** 安装 Docker Compose 与 Node.js 20+，在仓库根目录执行：

```bash
docker compose -f apps/docker-compose.yml up -d --build --wait
node scripts/seed-demo.mjs
node scripts/seed-demo.mjs --check
```

打开 [http://localhost:8088](http://localhost:8088)，使用初始化命令输出的观众账号及本地演示凭据登录。进入「关注」，即可浏览初始化的作品。

[运行环境、端口及演示数据](docs/local-setup.md) · [API 接口清单](docs/routes-snapshot.md)

<a id="docs"></a>
<a id="engineering"></a>
<a id="recovery"></a>

## 工程文档

| 主题 | 文档 |
| :--- | :--- |
| 系统设计 | [工程手册](docs/project-guide.md) · [架构说明](docs/architecture.md) |
| 后端实战 | [互动回执与业务实验](docs/interaction-lab.md) · [分片上传](docs/chunked-upload-design.md) |
| 测试与运维 | [性能报告](docs/feed-performance.md) · [部署验收](docs/deployment-validation.md) |
| 接口与前端 | [API 清单](docs/routes-snapshot.md) · [前端设计](docs/frontend-redesign.md) |

当前项目采用模块化单体，并非微服务；推荐是轻量文本向量方案，媒体默认使用本地存储。测试数据来自隔离或本机开发环境，互动异步写入仍存在一致性窗口。[工程手册与已知限制](docs/project-guide.md)

---

<p align="center"><sub>PulseFeed · Go 短视频分发与推荐系统</sub></p>
