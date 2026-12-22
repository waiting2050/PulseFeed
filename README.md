[![PulseFeed · 短视频分发与推荐系统，点击观看 10 秒操作演示](docs/screenshots/discovery-cover.jpg)](docs/screenshots/tour.gif)

<p align="center">
  <a href="docs/screenshots/tour.gif"><strong>观看演示</strong></a>　·　<a href="#design">分发架构</a>　·　<a href="#verify">性能实测</a>　·　<a href="#quickstart">本地启动</a>　·　<a href="docs/routes-snapshot.md">API 文档</a>
</p>

**PulseFeed** 用 Go 和 React 实现了从视频发布到个性化推荐的完整流程。用户可以搜索作品、收藏短片，也可以从关注流或收藏夹跨页连播，返回时继续浏览原来的位置。

<a id="tour"></a>

<details>
<summary><strong>界面预览</strong>　搜索、连播与个人收藏</summary>

<p align="center">
  <a href="docs/screenshots/search-390.jpg"><img width="31%" src="docs/screenshots/search-390.jpg" alt="按标题搜索星湖并筛选近 7 天的作品"></a>
  <a href="docs/screenshots/watch-390.jpg"><img width="31%" src="docs/screenshots/watch-390.jpg" alt="手机端作品详情、倍速和连播"></a>
  <a href="docs/screenshots/library-390.jpg"><img width="31%" src="docs/screenshots/library-390.jpg" alt="手机端个人主页与收藏网格"></a>
</p>

[桌面端](docs/screenshots/feed-1440.jpg) · [发布与截帧](docs/screenshots/publish-frame.jpg) · [完整演示](docs/project-guide.md#tour)

</details>

<a id="design"></a>

## 一条视频如何进入关注流

启用消息队列后，发布接口把作品和待投递事件写入同一个 MySQL 事务。事务提交后，API 就能返回，粉丝收件箱由后台 Worker 异步更新。

![关注流分发。Relay 将事件投递到 RabbitMQ，Worker 为粉丝数少于一万的作者推送，达到一万后改写作者发件箱。](docs/screenshots/following-path.svg)

**推拉分界点为 1 万粉丝。** 以百万粉丝作者为例，逐人推送需要更新百万份收件箱。改为拉取后，Worker 只更新一份作者索引，代价是读者打开关注流时需要合并更多数据。

[分发 Worker](apps/api/internal/application/clip/fanout_worker.go)　·　[关注流合并](apps/api/internal/application/feed/following.go)　·　[系统全景](docs/project-guide.md#design)

<a id="engineering"></a>
<a id="recovery"></a>

### 故障恢复与并发控制

- **发布中断**　[Relay](apps/api/internal/application/outbox/relay.go) 在收到 RabbitMQ 确认后标记投递成功。若进程在确认后、标记前退出，事件可能重复投递。[故障演练](docs/deployment-validation.md)
- **互动重放**　先点赞、再取消，随后重发第一次点赞请求。在成功回执有效期内，服务返回[原请求结果](apps/api/internal/infra/persistence/interaction/receipt.go)，作品仍保持未点赞状态。[跨实例测试](apps/api/test/integration/action_count_integration_test.go)
- **热点回源**　[Feed 服务](apps/api/internal/application/feed/service.go) 用 singleflight 合并进程内同页请求。复制公共结果后，再填充各自的点赞与收藏状态。

<details>
<summary><strong>四种信息流</strong>　最新、热门、关注与推荐的读取路径</summary>

| 场景 | 数据路径 |
| --- | --- |
| [最新](apps/api/internal/application/feed/service.go) | 按发布时间和 ID 翻页，页缓存配合 singleflight 合并并发回源，空结果短期缓存。 |
| [热门](apps/api/internal/application/feed/hot.go) | 合并最近 60 个 Redis 分钟桶的互动净变化。MySQL 兜底按累计互动和发布时间衰减计算，排名可能不同。 |
| [关注](apps/api/internal/application/feed/following.go) | 合并关注作者的推送与拉取结果，批量补齐卡片和计数。 |
| [推荐](apps/api/internal/application/feed/for_you.go) | 过滤近期曝光，用历史播放和完播构建兴趣向量。跳过整页缓存，卡片不足时最多再读一轮。 |

标题经 [N-gram 特征哈希](apps/api/internal/domain/embedding/hash_ngram.go) 生成 256 维向量。相似度依赖文本片段重合，对同义表达的识别能力有限。分页快照固定时间基准，互动计数仍会变化。

</details>

<a id="verify"></a>

## 性能实测

在版本 `7bb258c` 上，本机通过 Nginx 以 **60 QPS** 连续读取最新流首页 1 小时。共完成 **216,000 次请求**，零失败、零跳过。下图每个点代表一分钟，P99 最高为 6.58 ms。

[![一分钟一个采样点，最新流首页 P95 与 P99 延迟曲线，横轴为分钟，纵轴为毫秒](docs/screenshots/latest-latency.svg)](docs/soak-2026-12-22.csv)

另外两组实验分别测量数据库查询次数和 HTTP 吞吐量。均为本地列表读取，不包含视频传输。

| 实验条件 | 观测结果 |
| --- | --- |
| [同页冷缓存](docs/latest-evidence.md) · 10 批 × 64 并发 | 关闭页缓存时执行 640 次列表 SQL，每批从空缓存开始时共 10 次。 |
| [短时压测](docs/feed-performance.md) · 1,000 并发 × 10 秒 | 复用上游连接并合并同页读取后，吞吐量从 2,002 升至 2,957 QPS，P99 仍达 732 ms。 |

[逐分钟数据](docs/soak-2026-12-22.csv)　·　[复测条件与局限](docs/project-guide.md#verify)　·　[Grafana 面板](docs/screenshots/grafana.png)

<a id="quickstart"></a>

## 本地启动

安装 Docker Compose 和 Node.js 20+，在仓库根目录运行以下命令。

```sh
docker compose -f apps/docker-compose.yml up -d --build --wait
node scripts/seed-demo.mjs
node scripts/seed-demo.mjs --check
```

打开 [localhost:8088](http://localhost:8088)，使用终端显示的观众账号和本地 `.pulsefeed-demo-8090.json` 中的密码登录。进入「关注」即可查看三条演示短片。

**仅体验界面**　解压仓库 ZIP 后打开 [scripts/demo/index.html](scripts/demo/index.html)。离线版使用模拟数据，刷新后重置。

[环境配置](docs/local-setup.md)　·　[工程手册](docs/project-guide.md)　·　[自动化测试](https://github.com/waiting2050/PulseFeed/actions/workflows/ci.yml)

<a id="changes"></a>

## 项目来源与边界

项目参考 [GCFeed](https://github.com/LeoninCS/GCFeed/tree/2e08ea17568e20877071080781e1b044552aee92)。PulseFeed 在互动回执、跨页连播和性能验证上做了进一步实现，详见[源码对照](docs/project-guide.md#changes)。

推荐采用标题文本向量与播放行为，语义匹配能力有限。互动异步写入会有短暂延迟，多实例部署还需共享媒体存储。
