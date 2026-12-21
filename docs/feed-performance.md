# Feed 延迟、监控与稳定性验证

## 1000 并发对照

在 Docker Desktop 的独立 Compose 项目中保留同一批 25 条作品。Node 从 Windows 宿主机匿名读取最新流首屏，每页 20 条，每档发压 10 秒，QPS 计入末批请求等待时间。对照基线为 82e45b9。下表均无失败。

| 入口与改动 | 请求数 | QPS | P95 毫秒 | P99 毫秒 |
|---|---:|---:|---:|---:|
| API 基线 | 26133 | 2545.93 | 468.13 | 768.08 |
| API 共享读页 | 36888 | 3620.04 | 320.59 | 739.66 |
| Nginx 基线 | 20622 | 2001.75 | 586.58 | 897.14 |
| 仅复用上游连接 | 26268 | 2546.13 | 519.63 | 779.51 |
| 复用连接并共享读页 | 30249 | 2956.58 | 349.90 | 732.05 |

Nginx 每个进程最多保留 32 条空闲 API 连接。Feed 仍逐请求读取缓存版本，版本相同且页面摘要一致的重叠请求才会共用 Redis 读取、解码和必要的数据库回源。缓存命中指标按请求计，实际 Redis 读取次数可能更少。关注和互动状态分别组装，单个请求取消不影响其他等待者。

经 Nginx 观察到吞吐提升约 48%，P99 降低约 18%。单轮短测受本机负载、预热和连接建立影响。高并发 P99 仍超过 700 毫秒，需另测跨机访问、混合读写和视频传输。此处使用项目 nginx.conf 与 Nginx 1.27.5，未加载视频。

## 复测

在隔离环境中启动 API、Worker、Web、MySQL、Redis 与 RabbitMQ，先导入可读作品。完整监控需启用 Compose 的 monitoring profile。以下端口对应默认配置，脚本只访问回环地址。

```sh
node scripts/bench-feed.mjs --port=8088 --concurrency=100:5,500:5,1000:10
node scripts/soak-feed.mjs 8088 8090 60 > soak.jsonl
```

第二个命令按分钟调用基准脚本，首个端口负责 Web 请求，第二个端口采集 API 指标。每分钟先预热 10 次，再按 60 QPS 读取 60 秒。每行 JSON 对应一个采样点，首行为初值。出现请求失败、API 初始化时间变化或 CPU 累计值回退会提前终止。跳过发压计划也会使退出码非零。虚拟机内核估算的启动时间可能漂移，因此使用注册指标时固定的时间戳。

## 告警排查

Prometheus 每 15 秒抓取和评估。打开 /targets 检查 API、Worker，打开 /alerts 查看触发状态。规则只负责检测。要推送通知，还需配置 Alertmanager 和接收渠道。

| 规则 | 条件 | 优先检查 |
|---|---|---|
| PulseFeedTargetDown | 抓取失败持续 1 分钟 | 服务健康、网络、抓取地址 |
| PulseFeedHTTPFailures | 5 分钟至少 100 次请求且 5xx 超过 1%，持续 2 分钟 | API、数据库及依赖错误日志 |
| PulseFeedSlowReads | 同场景 5 分钟至少 100 次读取且超过 5% 慢于 500 毫秒，持续 3 分钟 | 对照缓存错误与数据库连接等待，另查代理耗时 |
| PulseFeedDBPoolPressure | 已用连接超过上限的 90%，持续 3 分钟 | go_sql_wait_count_total、慢查询与锁等待 |
| PulseFeedOutboxDelayed | 最早到期的 pending 事件逾期超过 60 秒，持续 1 分钟 | Relay 进程、RabbitMQ 路由和确认 |
| PulseFeedOutboxProbeFailed | 查询失败持续 1 分钟 | Worker 到 MySQL 的连接及索引 |
| PulseFeedCacheErrors | 5 分钟缓存错误达到 10 次，持续 1 分钟 | Redis、回源峰值 |
| PulseFeedDeadLetters | 5 分钟内死信计数增加 | 按队列查看归档、确认版本及重放条件 |

Worker 抓取时通过 idx_outbox_dispatch 读取最早到期时间，查询预算 1 秒。无到期任务返回 0，失败返回 -1。此指标不含尚未到重试时间的任务，也不等于 RabbitMQ 内部积压。规则阈值是初始值，需结合实际流量校准。CI 使用 promtool 对各规则的触发和恢复进行模拟测试。
