<div align="center">

<img src="docs/screenshots/pulsefeed.svg" alt="PulseFeed" width="104">

# PulseFeed

### 一个围绕 Feed 分发与消息可靠性的 Go 短视频系统

从作品发布、异步分发，到关注流聚合与个性化推荐。

<p>
  <a href="https://github.com/waiting2050/PulseFeed/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/waiting2050/PulseFeed/ci.yml?branch=main&label=CI&logo=github" alt="CI status"></a>
  <img src="https://img.shields.io/badge/Go-Gin-00ADD8?logo=go&logoColor=white" alt="Go and Gin">
  <img src="https://img.shields.io/badge/MySQL-Redis-4479A1?logo=mysql&logoColor=white" alt="MySQL and Redis">
  <img src="https://img.shields.io/badge/RabbitMQ-Worker-FF6600?logo=rabbitmq&logoColor=white" alt="RabbitMQ and Worker">
  <img src="https://img.shields.io/badge/Docker_Compose-React-2496ED?logo=docker&logoColor=white" alt="Docker Compose and React">
</p>

<a href="docs/screenshots/tour.gif"><strong>▶ 观看 10 秒产品演示</strong></a>
&nbsp;·&nbsp;
<a href="docs/project-guide.md#tour">完整功能导览</a>
&nbsp;·&nbsp;
<a href="docs/routes-snapshot.md">API 清单</a>

</div>

<p align="center">
  <img src="docs/screenshots/feed-1440.jpg" alt="PulseFeed 桌面端视频发现与 Feed 页面" width="82%">
</p>

<p align="center">
  <sub>桌面端浏览 · 视频播放 · 搜索互动 · 个人主页</sub>
</p>

---

## 项目是什么

PulseFeed 是一个使用 **Go** 构建的短视频应用。它不只是视频列表和 CRUD：项目重点实现了发布事件可靠投递、推拉结合的关注流、缓存回源合并，以及 API 与后台 Worker 的协作。

**项目形态：模块化单体 + 独立 Worker。** 当前没有拆成微服务；API 与 Worker 共享领域模型和基础设施，通过 MySQL、Redis 与 RabbitMQ 协作。

## 核心设计

<table>
  <tr>
    <td width="50%">
      <strong>01 · 可靠发布</strong><br>
      作品与 Outbox 事件在同一 MySQL 事务提交；Relay 投递 RabbitMQ，收到 publisher confirm 后再标记完成。<br>
      <a href="apps/api/internal/application/outbox/relay.go">查看 Relay 实现</a>
    </td>
    <td width="50%">
      <strong>02 · 推拉结合 Feed</strong><br>
      普通作者将作品分发到粉丝 Inbox；大作者写入自己的 Outbox，读取时再合并，避免发布时对大量粉丝逐一写入。<br>
      <a href="apps/api/internal/application/clip/fanout_worker.go">查看分发 Worker</a>
    </td>
  </tr>
  <tr>
    <td width="50%">
      <strong>03 · 并发回源控制</strong><br>
      Feed 页缓存配合进程内 singleflight 合并同页并发回源；用户相关状态独立组装，避免把个性化结果混进共享缓存。<br>
      <a href="apps/api/internal/application/feed/service.go">查看 Feed 服务</a>
    </td>
    <td width="50%">
      <strong>04 · 幂等与异步处理</strong><br>
      对消息重复投递、互动重试和分发重复写入分别设置幂等边界；Worker 承担耗时的分发与持久化任务。<br>
      <a href="docs/project-guide.md#recovery">查看恢复与重放设计</a>
    </td>
  </tr>
</table>

## 一条核心链路

<p align="center">
  <img src="docs/screenshots/following-path.svg" alt="作品发布经过 MySQL Outbox、Relay、RabbitMQ 和 Worker，最终进入粉丝 Inbox 或作者 Outbox" width="96%">
</p>

1. API 在一个事务中写入作品和待投递事件，提交后返回。
2. Relay 读取 Outbox，向 RabbitMQ 发布并等待 broker confirm。
3. Worker 消费事件：普通作者写粉丝 Inbox，大作者更新作者 Outbox。
4. 关注流读取 Inbox 与已关注大作者的 Outbox，合并排序、去重并补齐作品卡片。

**取舍：** 推拉结合降低大作者发布时的写放大，但增加了关注流读取时的合并成本。当前按 10,000 粉丝阈值切换分发策略，这是项目的实现参数，不是通用最佳值。

## 工程验证

<table>
  <tr>
    <td align="center" width="33%">
      <h2>216,000</h2>
      <strong>连续成功请求</strong><br>
      <sub>60 QPS · 60 分钟 · 零失败</sub>
    </td>
    <td align="center" width="33%">
      <h2>6.58 ms</h2>
      <strong>分钟 P99 最高值</strong><br>
      <sub>本机固定速率最新流读取</sub>
    </td>
    <td align="center" width="33%">
      <h2>2,956 QPS</h2>
      <strong>Nginx 入口短测吞吐</strong><br>
      <sub>1,000 并发 · P99 约 732 ms</sub>
    </td>
  </tr>
</table>

这些数据来自不同测试，不能互相替代：一小时测试验证固定 60 QPS 下的持续读取；1,000 并发数据是本机 10 秒短测，尾延迟仍然偏高，**不代表线上容量或高并发问题已经解决**。

项目还包含真实 MySQL / Redis / RabbitMQ 集成测试、Go race 检测、Web 构建与测试、Docker Compose 镜像构建，以及 Prometheus / Grafana 监控配置。

- [一小时稳定性测试与原始数据](docs/feed-performance.md)
- [缓存回源、SQL 执行计划与证据](docs/latest-evidence.md)
- [部署验收与故障恢复](docs/deployment-validation.md)
- [CI 工作流](.github/workflows/ci.yml)

## 本地运行

需要 Docker Compose 与 Node.js 20+。在仓库根目录执行：

```bash
docker compose -f apps/docker-compose.yml up -d --build --wait
node scripts/seed-demo.mjs
```

打开 **http://localhost:8088**，使用初始化命令输出的观众账号登录。

只想先看界面？也可以直接打开 [离线演示页](scripts/demo/index.html)。离线版使用模拟数据，不连接后端。

## 技术栈

<p align="center">
  <img src="https://skillicons.dev/icons?i=go,gin,mysql,redis,rabbitmq,docker,react,ts,vite,prometheus,grafana&perline=6" alt="Go, Gin, MySQL, Redis, RabbitMQ, Docker, React, TypeScript, Vite, Prometheus and Grafana">
</p>

## 项目文档

| 想了解什么 | 从这里开始 |
| --- | --- |
| 架构、关键流程、设计取舍 | [项目工程手册](docs/project-guide.md) |
| 模块边界与系统结构 | [架构说明](docs/architecture.md) |
| 本地启动、环境变量与演示数据 | [本地启动指南](docs/local-setup.md) |
| API 路由与请求示例 | [API 清单](docs/routes-snapshot.md) |
| 性能测试、监控与告警 | [性能与监控报告](docs/feed-performance.md) |

---

<div align="center">
  <sub>Built with Go · Designed around reliable delivery, feed fanout and measurable engineering trade-offs.</sub>
</div>
