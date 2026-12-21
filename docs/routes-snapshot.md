# PulseFeed 路由与端口快照

> 生成时间：2026-11-02；2026-11-06 按 `router.go` 与 `docker-compose.yml` 复核字段、字符上限与可配置端口；2026-11-07 终检 QoS 字段与 SPA 深链回落；2026-11-13 以 `router.go` 为唯一事实来源全量重核，补齐 3 条公开主页路由与运维/静态路由，修正字段层错误。
> 依据 `apps/api/internal/interfaces/http/router/router.go` 实际注册路由（第 204-264 行）与 `apps/docker-compose.yml`。
> 所有 JSON 接口统一返回 `{code, message, data}`，成功 `code=0`；`/metrics` 与 `/uploads/*` 例外，见 2.7。

## 1. 鉴权约定

- **公开**：无需 token，且不解析 token。
- **可选 JWT**：携带合法 `Authorization: Bearer <token>` 时回显读者身份相关字段（如 `liked` / `following` / `is_self`），不携带也能读取。
- **必须 JWT**：缺失或失效返回 401。
- **内部 token**：必须携带 `X-Internal-Token: <internal.token>`。
- 前端写请求（非 GET/HEAD）统一携带 `Idempotency-Key`：发布要求非空，同 key 返回同一 clip；评论允许缺省，同 key 重放返回同一评论；点赞/收藏/关注由唯一行天然幂等。互动、关注、评论接口对去空白后超 128 字符的 key 返回 400。
- 错误响应同一信封：`{code, message, data}`，`code!=0` 且 HTTP 状态码对应语义（400 参数、401 未登录、403 非本人、404 不存在、409 冲突）。

## 2. HTTP 路由清单

共计 44 条注册项：POST 11、GET 20、PUT 4、PATCH 2、DELETE 6，另含 `GET/HEAD /uploads/*` 一条静态路由。方法统计与 `router.go` 逐行注册一致。

### 2.1 账号与用户

| 方法 | 路径 | 鉴权 | 请求要点 | 响应 data 要点 |
|---|---|---|---|---|
| POST | `/api/users` | 公开 | `{account, password, nickname}` | `{user_id, account, nickname, avatar_url, bio}` |
| POST | `/api/sessions` | 公开 | `{account, password}` | `{access_token, token_type, expires_in, user_id, account}` |
| DELETE | `/api/sessions/current` | 必须 JWT | 空 | 无响应体（HTTP 204） |
| GET | `/api/users/me` | 必须 JWT | — | `{user_id, account, nickname, avatar_url, bio}` |
| PATCH | `/api/users/me` | 必须 JWT | `{nickname?, avatar_url?, bio?}` | 更新后的资料 `{user_id, account, nickname, avatar_url, bio}` |
| GET | `/api/users/:userId` | 公开 | — | `{user_id, account, nickname, avatar_url, bio}` |
| GET | `/api/users/:userId/clips` | 公开 | `?cursor=&limit=` | `{items:[{clip_id,creator_id,title,description,video_url,cover_url,duration_ms,published_at}], next_cursor, has_more}` |
| GET | `/api/users/:userId/relation` | 可选 JWT | — | `{user_id, following_count, follower_count, following, is_self}` |
| GET | `/api/users/:userId/following` | 公开 | `?cursor=&limit=` | `{items:[{user_id,nickname,avatar_url,bio,followed_at}], next_cursor, has_more}` |
| GET | `/api/users/:userId/followers` | 公开 | `?cursor=&limit=` | 同上 |

> `/users/:userId/relation` 在匿名访问时 `following=false`、`is_self=false`；关注/粉丝列表路由不解析 token，因此不区分读者身份。

### 2.2 Feed 与推荐读取

| 方法 | 路径 | 鉴权 | 请求要点 | 响应 data 要点 |
|---|---|---|---|---|
| GET | `/api/feed` | 可选 JWT | `?scene=latest\|following\|for-you\|hot&cursor=&limit=` | `{items:[{clip_id,creator_id,creator:{user_id,nickname,avatar_url,following},title,description,video_url,cover_url,duration_ms,published_at,like_count,save_count,comment_count,play_count,liked,saved}], next_cursor, has_more}` |
| POST | `/api/feed-search` | 可选 JWT | `{scene, cursor, limit}` | 同上（`GET /api/feed` 的等价别名，当前无前端调用） |

> `scene` 必填，取值仅 `latest` / `following` / `for-you` / `hot`，缺失或非法返回 400；`limit` 缺省 20，最大 50。
> `scene=following` 与 `scene=for-you` 要求登录，匿名访问返回 401；`latest` / `hot` 可匿名。
> `POST /api/feed-search` 与 `GET /api/feed` 共用同一个应用服务方法，唯一区别是参数从 JSON body 读取；保留它是为兼容偏好 body 传参的客户端，当前前端只调用 `GET /api/feed`。

### 2.3 发布与上传

| 方法 | 路径 | 鉴权 | 请求要点 | 响应 data 要点 |
|---|---|---|---|---|
| POST | `/api/clips` | 必须 JWT | `Idempotency-Key`（必填）+ `{title, description?, video_url, cover_url, duration_ms?}` | `{clip_id, creator_id, title, description, video_url, cover_url, duration_ms, published_at}` |
| DELETE | `/api/clips/:clipId` | 必须 JWT | `Idempotency-Key` | 无响应体（HTTP 204） |
| GET | `/api/clips/:clipId` | 公开 | — | `{clip_id, creator_id, title, description, video_url, cover_url, duration_ms, published_at}` |
| GET | `/api/users/me/clips` | 必须 JWT | `?cursor=&limit=` | `{items:[clip], next_cursor, has_more}`，`clip` 字段同 `POST /api/clips` 响应 |
| POST | `/api/uploads` | 必须 JWT | `multipart/form-data: file, kind` | `{url, kind, cover_url?, duration_ms?}`；`kind` 取值 `video` / `cover` / `avatar`，缺省 `video` |

> `description` 可选，按字符（rune）计上限 1000，超限返回 400 且不截断；为空表示未填写。
> 标题按字符计上限 128；昵称上限 64；评论上限 1000。均先去首尾空白再判定。
> `duration_ms` 为 0 或缺省表示未探测到时长；`cover_url` 缺省表示未生成首帧，前端使用占位封面。
> 上传媒体文件时会调用 ffprobe/ffmpeg：工具缺失只记录 warning，接口仍返回 201，不影响发布。
> 上传产物的静态回读路径为 `/uploads/<kind>/<filename>`，见 2.7。

### 2.4 互动（点赞/收藏/评论）

| 方法 | 路径 | 鉴权 | 请求要点 | 响应 data 要点 |
|---|---|---|---|---|
| PUT | `/api/clips/:clipId/like` | 必须 JWT | 空 | `{clip_id, action_type, active, like_count}` |
| DELETE | `/api/clips/:clipId/like` | 必须 JWT | 空 | 同上 |
| PUT | `/api/clips/:clipId/save` | 必须 JWT | 空 | `{clip_id, action_type, active, save_count}` |
| DELETE | `/api/clips/:clipId/save` | 必须 JWT | 空 | 同上 |
| POST | `/api/clips/:clipId/comments` | 必须 JWT | `{content}` | `{id, clip_id, user_id, user_nickname, user_avatar_url, content, created_at, comment_count}` |
| DELETE | `/api/comments/:commentId` | 必须 JWT | — | `{comment_id, status, comment_count}` |
| GET | `/api/clips/:clipId/comments` | 公开 | `?cursor=&limit=` | `{items:[{id,clip_id,user_id,user_nickname,user_avatar_url,content,created_at}], next_cursor, has_more}` |

### 2.5 播放上报、关注、消息、播放配置

| 方法 | 路径 | 鉴权 | 请求要点 | 响应 data 要点 |
|---|---|---|---|---|
| POST | `/api/clip-play-events` | 必须 JWT | `{event_id, clip_id, event_type, scene, request_id, watch_ms, completed}` | `{event_id}` |
| PUT | `/api/users/me/following/:targetUserId` | 必须 JWT | 空 | `{user_id, target_user_id, status, following, following_count, follower_count}` |
| DELETE | `/api/users/me/following/:targetUserId` | 必须 JWT | 空 | 同上 |
| GET | `/api/users/me/following` | 必须 JWT | `?cursor=&limit=` | `{items:[{user_id,nickname,avatar_url,bio,followed_at}], next_cursor, has_more}` |
| GET | `/api/users/me/followers` | 必须 JWT | `?cursor=&limit=` | 同上 |
| GET | `/api/messages` | 必须 JWT | `?cursor=&limit=` | `{items:[{id,actor_id,kind,target_id,title,content,event_id,read,read_at,created_at}], next_cursor, has_more}` |
| GET | `/api/message-stats/unread` | 必须 JWT | — | `{unread}` |
| PATCH | `/api/messages` | 必须 JWT | `{ids?}` | `{marked, all}`；`marked` 为实际更新行数，`all` 表示本次为全部已读 |
| GET | `/api/playback-config` | 必须 JWT | — | `{preload_count, qos_sample_rate, buffer_ms}` |
| PUT | `/api/playback-config` | 必须 JWT | `{preload_count?, qos_sample_rate?, buffer_ms?}` | 更新后的 `{preload_count, qos_sample_rate, buffer_ms}` |
| GET | `/api/preload-clips` | 必须 JWT | — | `{items:[{clip_id, media_url, cover_url, duration_ms}]}` |
| POST | `/api/playback-qos-reports` | 必须 JWT | `{clip_id, event_id, latency_ms, stall_count, completed, client_info?}` | `{inserted}` |

> **播放事件字段**：`event_type` 白名单为 `exposed` / `play` / `complete` / `skip`，其他值返回 400；缺省（空字符串）按旧客户端语义视为 `play`。`scene` 允许为空，非空时必须属于 Feed 四种场景之一。旧字段 `play_duration_ms` 与 `impression` 仍被接收以兼容老客户端，新客户端只应发送上表字段。
> **已读**：`ids` 缺省或为空数组时退化为“全部已读”；传入非空数组时只更新指定 ID。
> **播放配置**：`preload_count` 默认 8、范围 1–32；`qos_sample_rate` 默认 0.1、范围 (0, 1]；`buffer_ms` 默认 2000、范围 500–10000。越界值由服务端夹取到边界，零值替换为默认值。
> **QoS 幂等**：以 `event_id` 唯一键幂等，重复上报返回 `inserted=false`，不重复聚合；`client_info` 为可选字符串，前端放入 `{"duration_ms":<实际播放时长>}`。
> 消息队列的死信交换机、重试上限与 406 旧队列处理不属于 HTTP 契约，见 `docs/architecture.md` 2.2.1。

### 2.6 内部接口（`X-Internal-Token`）

本节 5 条均要求 `X-Internal-Token: <internal.token>`，不使用 JWT；缺失或错误返回 401。

| 方法 | 路径 | 请求要点 | 响应 data 要点 |
|---|---|---|---|
| POST | `/internal/recommendation-candidates` | `{viewer_id, limit}` | `{viewer_id, items:[{clip_id,creator_id,published_at,hot_score,has_embedding}]}` |
| GET | `/internal/impression-decisions` | `?viewer_id=&clip_id=` | `{viewer_id, clip_id, should_show, reason, last_played_at}` |
| GET | `/internal/impressions` | `?viewer_id=&days=` | `{viewer_id, days, items:[{viewer_id,clip_id,day,play_count,completed_count,first_played_at,last_played_at}]}` |
| POST | `/internal/messages` | `{receiver_id, actor_id, target_id, kind, title, content, event_id}` | `{inserted}` |
| POST | `/internal/playback-qos-reports` | 同 `/api/playback-qos-reports` | `{inserted}` |

### 2.7 运维与静态资源

| 方法 | 路径 | 鉴权 | 响应要点 |
|---|---|---|---|
| GET | `/health` | 公开 | `{code:0, message:"ok", data:{status:"ok"}}` |
| GET | `/metrics` | 公开 | Prometheus 文本格式，**不使用** `{code,message,data}` 信封 |
| GET / HEAD | `/uploads/*filepath` | 公开 | 上传产物静态回读，支持 Range；不存在的文件返回 404 |

## 3. 规划中（未实现）接口

截至本次核对，**没有仅存在于规划中的 HTTP 路由**：`router.go` 注册的 44 条全部已实现，本文件所列即全部可用接口。

后续若出现“已设计、未实现”的接口，统一登记在本节并标注“规划中”，不得混入第 2 节的已实现表格；实现并验证后再移入对应小节。

## 4. 容器端口与网关转发

宿主端口均可由 `apps/.env` 覆盖（模板 `apps/.env.example`）；下表为默认映射，容器内端口固定。

| 服务 | 默认宿主端口 | 覆盖变量 | 容器 | 说明 |
|---|---|---|---|---|
| web | `8088` | `WEB_PORT` | `80` | 前端入口；nginx 将 `/api/`、`/uploads/` 原样转发到 `http://api:8090` |
| api | `8090` | `API_PORT` | `8090` | `/health`、`/metrics` 与全部业务路由 |
| worker | `19092` | `WORKER_METRICS_PORT` | `9092` | 默认值避开 Win11 Hyper-V 保留段 9020–9119 |
| mysql | `3307` | `MYSQL_PORT` | `3306` | 避免与本机 3306 冲突 |
| redis | `6380` | `REDIS_PORT` | `6379` | |
| rabbitmq | `5673` / `15673` | `RABBITMQ_PORT` / `RABBITMQ_UI_PORT` | `5672` / `15672` | 15673 为管理台 |
| prometheus | `19090` | `PROMETHEUS_PORT` | `9090` | 仅 `--profile monitoring`；9090 落在保留段，故默认映射 19090 |
| grafana | `3000` | `GRAFANA_PORT` | `3000` | 仅 `--profile monitoring` |

前端开发态（`npm run dev`）与容器态路径一致：均以 `/api`、`/uploads` 为前缀，无需区分环境改 baseURL。

前端页面路由（`/login`、`/feed`、`/publish`、`/messages`、`/playback`、`/clip/:clipId`）由 React Router 在浏览器内处理；容器内 nginx 以 `try_files $uri $uri/ /index.html` 回落到 `index.html`，刷新与直接粘贴深链不会 404。

## 5. 前端调用覆盖（核对记录）

`apps/web/src/lib/api.js` 覆盖了 2.1–2.5 中的绝大多数业务接口；以下已实现接口**当前前端未调用**：

| 接口 | 说明 |
|---|---|
| `POST /api/feed-search` | 前端只调用 `GET /api/feed` 翻页 |
| `DELETE /api/clips/:clipId` | 前端暂无删除作品入口 |
| `DELETE /api/comments/:commentId` | 前端暂无删除评论入口 |
| `GET /api/users/me/following` | 前端统一走公开的 `/api/users/:userId/following` |
| `GET /api/users/me/followers` | 前端统一走公开的 `/api/users/:userId/followers` |

`/internal/*`、`/health`、`/metrics` 与 `/uploads/*` 不属于前端业务调用，分别供内部服务、运维与媒体回读使用。

## 6. 本次核对方式

1. 从 `apps/api/internal/interfaces/http/router/router.go` 第 204-264 行提取全部 `POST/GET/PUT/PATCH/DELETE/Static` 注册，得到 44 条 `(方法, 路径)` 集合；
2. 与旧版文档第 2 节表格做集合比对，差集为 3 条公开主页路由（`/users/:userId/relation|following|followers`）与 3 条运维/静态路由（`/health`、`/metrics`、`/uploads/*`）；
3. 逐条对照各模块 `dto.go` 的 `json` tag 与 `router.go` 的中间件挂载位置，修正请求/响应字段与鉴权标注；
4. 用 `apps/web/src/lib/api.js` 的实际调用反向核对，确认所有前端路径均存在，并登记未被前端使用的接口。
