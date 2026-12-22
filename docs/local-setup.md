# 本地开发与演示数据

[返回项目首页](../README.md) · [导入演示数据](#demo)

<a id="setup"></a>

## 开发配置与独立演示

如需自定义配置，可从仓库根目录进入 `apps` 创建环境文件。已按默认配置启动的读者可跳过本节。

```bash
cd apps
test -f .env || cp .env.example .env
docker compose up -d --build --wait
```

<details>
<summary>Windows PowerShell 启动与端口冲突处理</summary>

```powershell
cd apps
if (!(Test-Path .env)) { Copy-Item .env.example .env }
docker compose up -d --build --wait
```

如果 Windows 拒绝绑定 8090，确认 18090 空闲后，可在同一个 PowerShell 窗口执行以下命令。容器间通信仍使用 8090。

```powershell
$env:API_PORT = "18090"
docker compose up -d --wait
Invoke-RestMethod http://localhost:18090/health
node ../scripts/seed-demo.mjs 18090
node ../scripts/seed-demo.mjs 18090 --check
```

用 Vite 单独开发前端时，在 `apps/web` 中设置 `$env:PULSEFEED_API = "http://127.0.0.1:18090"`，然后运行 `npm ci` 和 `npm run dev`。

</details>

| 默认服务 | 地址 |
| --- | --- |
| Web | [localhost:8088](http://localhost:8088) |
| API 健康检查 | [localhost:8090/health](http://localhost:8090/health) |
| RabbitMQ 管理台 | [localhost:15673](http://localhost:15673) |

<a id="demo"></a>

### 导入与核对演示内容

<details>
<summary>想在演示后只清掉示例数据？先用独立 Compose 项目启动</summary>

以下 PowerShell 命令从仓库根目录执行。先用 `docker compose ls -a` 和 `docker volume ls` 确认项目名 `pulsefeed-tour`、同名前缀卷和演示端口都未被使用。此项目只放示例数据。请在新窗口运行，避免修改日常开发配置。

```powershell
$env:MYSQL_PORT='23307'
$env:REDIS_PORT='26380'
$env:RABBITMQ_PORT='25673'
$env:RABBITMQ_UI_PORT='35673'
$env:WORKER_METRICS_PORT='29092'
$env:API_PORT='28090'
$env:WEB_PORT='28088'
docker compose -f apps/docker-compose.yml -p pulsefeed-tour up -d --build --wait
if ($LASTEXITCODE -ne 0) { throw '请先检查演示容器状态' }
Invoke-RestMethod http://127.0.0.1:28090/health -ErrorAction Stop
node scripts/seed-demo.mjs 28090
node scripts/seed-demo.mjs 28090 --check
```

打开 [独立演示站](http://localhost:28088)，用观众账号确认最新流有三条短片，关注流里有两位作者。重复执行导入命令应提示已导入。清理前检查项目里没有要保留的作品。以下命令会删除该独立项目的容器及其全部卷。不要对日常开发项目运行。

```powershell
docker compose -f apps/docker-compose.yml -p pulsefeed-tour down --volumes
if ($LASTEXITCODE -eq 0) { Remove-Item -LiteralPath .pulsefeed-demo-28090.json }
```

</details>

在本地开发环境启动 API 和 Worker 后，用 Node.js 20+ 从**仓库根目录**运行以下命令。它会通过 HTTP 写入 2 位作者、1 位观众、3 条原创短片、2 条关注、3 个赞和 1 条评论。

```bash
node scripts/seed-demo.mjs
```

| 晨光穿过山谷 | 月光下的星湖 | 暮色与远山 |
| --- | --- | --- |
| ![清晨](../scripts/demo/dawn.jpg) | ![星夜](../scripts/demo/moon.jpg) | ![夕阳](../scripts/demo/dusk.jpg) |

使用终端输出的观众账号登录，打开「关注」，点开视频后上下滑动。切换到星夜作品的作者账号，可以查看互动消息。异步分发可能需要几秒，列表未更新时点「刷新」。

- 如果 API 在 18090 端口，运行 `node scripts/seed-demo.mjs 18090`。
- 随机密码和执行进度保存在仓库根目录的 `.pulsefeed-demo-<端口>.json`，已被 Git 忽略。请保密。保留文件并串行重跑可跳过已完成步骤。运行 `node scripts/seed-demo.mjs 18090 --check` 可只读核对三条作品、封面和视频（默认端口可省略）。检查使用 GET 请求，不校验关注关系或完整播放。若重建了数据库，请先移走对应的进度文件。
- 想逐个请求查看响应，可在 VS Code REST Client 打开 [feed.http](feed.http)，修改端口后按顺序运行。只读示例覆盖最新流、游标翻页、详情、评论和热榜。
