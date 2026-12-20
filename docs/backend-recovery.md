# 后端验证 · 缓存回源与消息恢复

2026-12-20 · Windows 本机 · Intel Core Ultra 5 125H · Go 测试进程通过宿主端口连接 Docker 中的 MySQL、Redis 和 RabbitMQ。基于 `81a34e0` 及本次修改，测试直接调用 Go 服务和仓储，未替换正在运行的 API 或 Worker 镜像。

## RabbitMQ 确认了消息，为什么队列里还会是空的？

在独立交换机上使用没有匹配队列的路由键。修复前，发布端只等待 publisher confirm。RabbitMQ 确认了这次发布，Outbox 随即记录 `published`、`attempts=0`，实际没有队列收到事件。

修复后，[发布端](../apps/api/internal/infra/mq/rabbitmq.go) 设置 `mandatory` 并监听退回消息。对于无法路由的消息，RabbitMQ 先发回 `basic.return`，再发确认。共享发布通道由锁串行使用，每次只有一条待确认的消息。确认结果不明时，后续发布使用新通道，避免误读上一条的退回通知。

| 故障注入 | 验证结果 |
| --- | --- |
| 交换机存在、没有匹配队列 | 收到 `312 NO_ROUTE`，Relay 将事件保留为 `pending`，尝试次数变为 1 |
| 恢复队列绑定 | 测试将这条记录的重试时间提前，再次调用 Relay。原事件 ID 到达队列，状态变为 `published` |
| 向不存在的交换机投递 | 发布通道关闭。复用仍在线的连接，下一次向正确交换机发布成功 |
| 积压 32 条向量生成消息，取走一条后不 ACK 就关闭消费通道 | 启动项目的向量消费者后，32 个视频均写入 256 维向量，队列剩余 0 条 |

**边界**　路由成功说明至少有队列接收，无法保证所有预期的绑定都存在，也无法保证消费者已经处理。确认后、标记前崩溃仍可能重复投递。这里验证的是通道级恢复，未测试整个 Broker 重启或网络分区。

[恢复测试](../apps/api/test/integration/recovery_integration_test.go) · [Outbox 重投测试](../apps/api/test/integration/outbox_integration_test.go)

## 同一页被同时读取时，MySQL 承担多少次查询？

[缓存测试](../apps/api/test/integration/cache_recovery_integration_test.go) 在独立 schema 中插入 30 条可见视频，读取匿名最新流首屏，每页 10 条。每档执行 10 批，每批同时释放一组请求。逐次核对作品 ID、顺序、标题、页长和后续页标志。

| 每批并发 | 每种模式请求量 | 直接查库 | 冷缓存 + singleflight | 已预热 |
| ---: | ---: | ---: | ---: | ---: |
| 1 | 10 | 10 | 10 | 0 |
| 16 | 160 | 160 | 10 | 0 |
| 64 | 640 | 640 | 10 | 0 |

后三列统计实际进入 [ListLatestPage](../apps/api/internal/infra/persistence/feed/gorm.go) 的累计次数。冷缓存每批换一个隔离的版本前缀，保留真实 Redis 版本读取、二次查缓存、共享回源和回填。热缓存每批先读一次，预热不计入样本。两次独立运行的查询次数一致。

| 每批并发 | 直接查库 P95 | 冷缓存 P95 | 已预热 P95 |
| ---: | ---: | ---: | ---: |
| 1 | 4.97 / 11.64 ms | 16.06 / 29.63 ms | 4.31 / 8.99 ms |
| 16 | 20.63 / 58.35 ms | 9.21 / 25.74 ms | 3.89 / 14.02 ms |
| 64 | 102.92 / 122.13 ms | 67.90 / 39.05 ms | 29.96 / 13.27 ms |

斜线两侧按先后顺序列出两次运行。计时含应用层读取与结果校验，不含 HTTP、鉴权和视频传输。第二次运行时同机还在进行其他 Go 检查。单并发每次只有 10 个样本，最近秩 P95 就是最大值。冷缓存需要额外访问 Redis，单请求可能更慢。高并发下，能稳定观察到的是同一进程内减少重复查询。不能据此推算整站容量，也不能将冷缓存结果全部归因于 singleflight。

**Redis 故障**　主动关闭测试专用客户端后，读取版本失败，服务仍从 MySQL 返回完整首页。换回健康客户端后，第一次读取回填，第二次命中。三次读取共查库两次。没有停 Redis，也没有模拟连接超时。

## 复现

在本地测试环境启动 MySQL、Redis 和 RabbitMQ 后，进入 `apps/api` 运行。端口与环境变量见 [测试配置](../apps/api/test/integration/setup_integration_test.go)。

```bash
go test -tags=integration ./test/integration -count=1 -v -run '^(TestLatestCacheRecovery|TestRelayUnroutableRecovery|TestPublishChannelRecovery|TestEmbeddingBacklogRecovery)$'
```

上述四项测试使用独立 MySQL schema、Redis DB 15 的临时页键和独立 RabbitMQ 测试拓扑。仅运行指定用例即可复现，目前互动计数与会话测试已改为独立键前缀，清理时只删除当前前缀下的键。其他用例仍可能读写固定键，请使用专用测试环境。可用 `PULSEFEED_IT_REDIS_DB` 选择测试库（1–15，默认 15）。
