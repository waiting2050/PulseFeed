# 从页面操作到部署验证

[发现页](../apps/web/src/pages/FeedPage.jsx) · [分片上传](chunked-upload-design.md) · [SQL 对照](latest-evidence.md) · [自动化检查](../.github/workflows/ci.yml) · [回滚演练](../.github/workflows/rehearse.yml)

## 连点两次后，为什么还是红心？

初始未点赞，计数为 27。在 Chrome 中先点赞，紧接着取消。模拟接口让第一次请求比第二次晚返回，原页面最终显示已点赞、28。两次成功回调都能直接改同一张卡片。接口即使幂等，也无法决定两个不同操作的先后。

现在 [actionQueue.js](../apps/web/src/lib/actionQueue.js) 为每个视频和操作维护一个队列。卡片与详情共用同一组回调。用户操作立即改变显示，同一队列内一次只发送一个请求。

```mermaid
sequenceDiagram
    participant U as 观众
    participant Q as 页面队列
    participant A as API
    U->>Q: 点赞，显示 28
    Q->>A: PUT like
    U->>Q: 取消，显示 27
    A-->>Q: 确认已赞，计数 28
    Note over Q: 记住确认值，保留取消意图
    Q->>A: DELETE like
    alt 取消成功
        A-->>Q: 未赞，计数 27
    else 取消失败
        A-->>Q: 返回错误
        Q-->>U: 恢复最近确认值并提示
    end
```

**如果只丢弃旧响应呢？** 页面可能暂时显示正确，但两个请求并发到达 API 时，最后执行的可能仍是点赞。串行发送可以约束同一页面的写入顺序。超时后服务端是否已经执行仍有不确定性，跨标签页、Worker 消息乱序也需要单独验证。

[队列单测](../apps/web/src/lib/actionQueue.test.js) 包括失败回退、超时、独立收藏和切换账号。[浏览器回归](../apps/web/e2e/discover.cjs) 把首次响应延迟 400 ms，验证最终状态及请求顺序。消费者重放由 [Go 集成测试](../apps/api/test/integration/action_concurrency_integration_test.go) 单独验证。

## 换账号后，为什么不能直接续传？

甲传了一半，乙登录后选了同名文件。浏览器拿错上传 ID 会触发归属校验，乙不能接管甲的上传。还有一个更隐蔽的场景，甲重新剪辑视频，文件名和字节数恰好没变。此时只检查用户归属仍可能把旧分片和新分片合并。

| 哪一层 | 判断依据 | 失败时的处理 |
| --- | --- | --- |
| [浏览器](../apps/web/src/lib/api.js) | 账号、文件名、大小和按内容计算的本地指纹 | 未命中时新建上传，旧格式记录不参与匹配 |
| [API](../apps/api/internal/interfaces/http/upload/multipart.go) | 显式续传检查上传 ID 和用户归属。初始化自动复用还要求相同类型与整文件摘要 | 缺少可靠依据时不复用，仍受活跃会话上限约束 |
| 合并 | 有声明时校验最终文件 SHA-256 | 摘要冲突或文件不符，拒绝合并并清理临时分片 |

**代价是什么？** 大文件上传前要多读一遍。浏览器按 4 MiB 分块，避免一次把整个视频读进内存。各块摘要拼接后再计算得到的指纹仅用于本地匹配，不能当成服务端要求的整文件摘要。没有 Web Crypto 时仍可上传，但刷新后无法利用这份本地记录续传。

<a id="repair"></a>

## 对账刚读完数据库，用户又点了收藏怎么办？

假设数据库里有 8 次收藏。Worker 读取这个数字后，又有一次收藏写入 Redis，页面已经显示 9。此时如果直接用旧值覆盖，并把增量清零，新收藏就会暂时消失。

[Worker](../apps/api/cmd/worker/main.go) 启动的[对账任务](../apps/api/internal/infra/cache/action_repair.go) 先用 Redis WATCH 监视待提交记录、基线和分片计数。还有近期事件未提交时推迟处理。读取 MySQL 后，监视的键只要有变化，本次事务就无法提交。任务领取时把下次可执行时间延后一分钟，冲突或读取失败后仍有机会重试。

**为什么重复确认旧点赞不会提前放行？** 待提交记录按用户、动作和版本匹配。旧点赞确认只能移除对应版本，不能替新收藏确认。[回归测试](../apps/api/internal/infra/cache/action_repair_interleave_test.go) 在读取基线后插入新动作，模拟重复确认和读取失败，交替开启与取消 32 轮。测试使用内存 Redis 和模拟数据库，检查计数与任务是否保留。超过一小时的待提交记录不再阻塞对账，迟到的实际提交会再安排核对。

## CI 绿了，为什么新指标还没出现？

先区分检查代码和运行镜像。普通分支推送检查 Go 构建、vet、测试以及 Web 单测与构建。匹配路径的 PR 或 main 还会运行浏览器、真实依赖与竞态检测。[Compose 演练](../.github/workflows/rehearse.yml) 由编排、监控或演练文件等指定路径的 PR 变更触发，也可在工作流进入默认分支后手动运行。镜像只在临时 runner 使用，没有向生产服务器发布。

1. 看工作流和提交 SHA。确认运行了 `-tags=integration`，再核对镜像的 `org.opencontainers.image.revision`。
2. 分别查 API 和 Worker 的 `/metrics`。用 Prometheus 的 `up` 判断能否抓取，再看 `go_sql_wait_count_total` 是否带有两个进程的标签。
3. 确认 Grafana 的 `/api/health` 返回数据库就绪，且按 UID 能读到仪表盘。等待至少两次采样才有条件计算速率。没有连接等待时，平均等待时长允许留空。
4. 回退时先恢复 API，健康后再恢复 Worker 和 Web。检查三个容器实际运行的版本，再读取回退前导入的作品与媒体。这个实验不涉及破坏性数据库迁移的逆向恢复。

**一次实际故障**　[首次演练](https://github.com/waiting2050/PulseFeed/actions/runs/50619291715)中，三条演示作品已核对通过。Grafana 容器只运行了约一秒，健康请求遇到连接重置。只重试连接被拒绝的策略漏掉了这类错误。现在健康探测有时间上限，并确认仪表盘已经加载。

### 可复核的结果

| 提交 | 检查 | 证据 |
| --- | --- | --- |
| `a05cd81` | [CI](https://github.com/waiting2050/PulseFeed/actions/runs/50619616406) | 22 项 Web 单测、1 项演示脚本测试、四种宽度的 Chrome 交互、43 项真实依赖顶层测试和四个 Go 包的竞态检测通过 |
| `a05cd81` | [真实环境演练](https://github.com/waiting2050/PulseFeed/actions/runs/50619616404) | 重复导入后仍为 3 条作品。1440 和 390 像素窗口登录、浏览最新与关注、播放、收藏再取消，重新请求关注流核对状态和计数 |
| `a05cd81` → `6bc4b3f` | [切回基线](https://github.com/waiting2050/PulseFeed/actions/runs/50619616404/job/156194041116) | 24 条 PromQL 均能执行，连接池占用率和等待频率各有两个进程的样本。部分查询缺少样本。切回三个旧容器后复查作品、视频和封面通过 |
