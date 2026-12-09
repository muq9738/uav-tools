# HTTP API

默认 `127.0.0.1:8990`（`osgb-tiles-app` 未传参数启动桌面窗口或 `--browser` 模式时，本地界面使用随机 `127.0.0.1` 端口，并同时自动启动 `--https-addr 0.0.0.0:42225` 内置兼容服务，同端口自动识别明文 HTTP 与自签 HTTPS 请求；传 `--https-addr=off` 可关闭）。可选设置 `--token` 时，接口支持 `Authorization: Bearer <token>` 或 `?token=…`；留空则不启用鉴权。加 `--tls` 可将主监听地址也切换为内置 HTTPS（基于 Go 标准库 `crypto/tls`，自动生成并持久化自签证书到 `<data-dir>/tls/`，也可用 `--tls-cert` / `--tls-key` 指定外部证书）。

| 方法 | 路径 | 用途 |
| --- | --- | --- |
| GET | `/api/health` | 外壳版本与 native 可用性 |
| GET | `/api/config` | 数据目录、native 路径/能力/默认值、桌面能力、HTTPS 兼容地址与更新状态 |
| GET | `/api/doctor` | 数据目录写入、HTTPS 兼容地址与 native 能力检查 |
| POST | `/api/check-updates` | 触发桌面端签名自动更新检查（非桌面模式返回 501） |
| POST | `/api/jobs` | 创建任务 |
| POST | `/api/conversions/jobs` | 格式转换专用队列；支持原 `options` 请求体和扁平任务参数 |
| POST | `/task/create` | 兼容外部切片任务接口（`options.inputPath`/`outputPath`/`settings` → 201 Created） |
| GET | `/api/jobs` | 任务列表 |
| GET | `/api/jobs/{id}` | 任务详情与最终报告 |
| POST | `/api/jobs/{id}/cancel` | 请求取消（含正在暂停和已暂停的任务） |
| POST | `/api/jobs/{id}/pause` | 暂停排队任务或请求文件边界暂停 |
| POST | `/api/jobs/{id}/resume` | 将已暂停任务重新排队，必要时续用检查点 |
| GET | `/api/jobs/{id}/logs?after=0&limit=200` | 增量日志与下一游标 |
| GET | `/api/jobs/{id}/events?after=0` | SSE 状态、进度和日志 |
| GET | `/api/jobs/{id}/tiles/{path}` | 成功任务的 Cesium 预览资源；支持 Range，限制在输出目录内 |
| POST | `/api/pick-directory` | 桌面目录选择；无桌面支持 501 |
| POST | `/api/jobs/{id}/reveal` | 打开输出目录；无桌面支持 501，目录未创建 409 |

## 本机服务与证书设置

下列接口要求本机回环连接、回环 Host 和 `X-Jinggou-Settings: 1` 请求头。浏览器通过同源页面访问。启用 `--token` 时还需要访问令牌。

| 方法 | 路径 | 请求或结果 |
| --- | --- | --- |
| GET / PUT | `/api/settings/artifacts` | 读取或保存 `{"retentionDays":7}`，支持 1、7、30 天，默认 7 天。 |
| POST | `/api/artifacts/cleanup` | 手动清理超过已选保留期限的产物。可提交 `{"retentionDays":7}` 锁定确认框展示的期限，设置已变化时返回 409。返回 `files`、`bytes` 和 `skipped`。 |
| GET | `/api/settings/tls` | 查询开关与实际监听地址 |
| PUT | `/api/settings/tls` | `{"enabled":false}` 或 `{"enabled":true}`，成功后立即生效并持久化 |
| POST | `/api/settings/tls/test` | `{"url":"https://localhost:42225"}`，验证 TLS 握手、证书链和主机名，成功返回 `{"ok":true}` |

自动清理在启动时及此后每 24 小时检查一次。手动清理需要二次确认，两者均按任务结束时间和已保存的保留天数处理。清单覆盖格式转换的整套输出、补参照片与 POS/报告、抽帧本次新建的照片，含通过智图联动调用这些工具生成的文件。正在使用的目录会推迟清理。原始输入、修改过的文件、没有清单的旧产物及历史记录会保留。Terra 管理其原生模型、缓存及工程索引。

没有保存过开关时沿用当前启动模式的默认值。关闭兼容端口的 HTTPS 后，原端口继续接受 HTTP 请求，已启动的任务继续执行。显式启动的仅 TLS 主监听器由 `--tls` 或 `--tls-cert` / `--tls-key` 控制。

默认数据目录为系统配置目录下的 `uav-tools`。首次升级会迁移旧目录中的任务、日志及检查点。服务证书自动生成并复用；本机建模工作进程自动使用当前服务证书验证 HTTPS，远端服务仍需提供受信任且主机名匹配的证书。

## 智图联动与 DJI Terra 5.0.2

景构在已登录的 Windows 会话中连接 DJI Terra 5.0.2。本机第三方程序可以用任意 HTTP 客户端建工程、导入照片、提交重建和查询状态。景构串行操作 Terra 窗口。任务认领、素材来源、上传和业务回写由接入程序决定。

接口前缀为 `/api/terra-link`。服务只接受回环连接。原生客户端可省略 Origin，浏览器使用同源 Origin。启用 `--token` 时按本文开头的方式鉴权。设置写入和 webhook 测试另需 `X-Jinggou-Settings: 1`。

| 方法 | 路径（相对于前缀） | 用途 |
| --- | --- | --- |
| GET | 根路径 | 返回设置、四个内置 Terra 节点以及最近 300 条执行记录。每条记录包含自己的有序拓扑。 |
| GET / PUT | `/settings` | 读取或保存 `{"enabled":true,"webhookUrl":"…"}`。关闭开关后提交返回 409。 |
| POST | `/terra` | 必填 `name` 和 Windows 本机照片目录绝对路径 `photos`。可选 `client`、`taskId`、`run`。省略 run 时景构分配执行 ID 并跟踪独立任务。 |
| GET | `/terra?name=…` | 查询同名工程、重建状态、进度、OSGB 元数据是否存在及页面弹窗。 |
| POST | `/events` | 上报业务节点，或用 `{"run":"…","end":true}` 结束调用方流程。结束事件附带非空 message 表示异常结束。 |
| POST | `/alerts` | 上报 `{"run":"…","env":"…","taskId":"…","message":"…"}`，记录错误和 webhook 的 sent、failed 或 off 结果。 |
| POST | `/webhook-test` | 向保存的地址发送测试事件，也可以在请求中指定 webhookUrl。 |

**独立提交示例**

```json
{"client":"survey-app","name":"survey-042","photos":"D:\\survey\\photos"}
```

回执包含 run、missionId、uuid、missionDir、queuePosition 和 reconstruction3d。state 为 queued 表示新工程已入队，为 exists 表示同名工程已存在。调用方可按名称查询后决定是否沿用。景构每 30 秒更新重建节点并在重建失败时通知 webhook。

**带业务节点的执行**

首次向 `/events` 上报时，提供唯一的 run、taskId 和可选的 client、name、env、source、sourceLabel、topology。同一执行的拓扑可原样重报。每个业务节点声明 key、label、phase，可用 only 限定适用的 source。key 以英文字母开头，可包含字母、数字、下划线、点或连字符，最长 64 个字符。以下示例在准备素材与归档之间插入 Terra 的四个固定阶段。

```json
{"run":"survey-042-attempt-1","taskId":"042","client":"survey-app","node":"prepareInput","state":"succeeded","topology":[{"key":"prepareInput","label":"准备素材","phase":"输入"},{"key":"terraCreate"},{"key":"archive","label":"归档","phase":"交付"}]}
```

随后在提交重建时带上同一 run。terraCreate、terraImport、terraSubmit、reconstruct 的顺序、标签和状态由景构维护。省略 Terra 引用时，景构会把四个阶段列在拓扑末尾。业务节点可上报 pending、running、succeeded、failed、skipped 或 fallback。无声明的旧记录仍按实际上报的节点显示。接入程序结束且所有在途节点处理完后，景构将执行记为完成，失败节点或异常结束会使执行记为失败。

**Webhook**

接收端使用 HTTP POST 接收 JSON，返回 2xx 表示接收成功。错误事件包含 event（terra-link.error）、at、message，以及有值时的 run、taskId、env。测试使用 terra-link.test。已有飞书或 Lark 自定义机器人地址使用相应的卡片协议和回执，其他地址直接接收通用 JSON。地址留空时仍记录错误。

Terra 提交过程中出错时，景构保留失败阶段、原始提示和工程身份。对于标准单按钮文本提示，景构通过 Terra 确认并检查首页是否就绪。需要选择、输入或执行自定义操作的提示会留给操作员处理。

## 任务创建

创建示例：

```json
{"input":"/data/osgb","output":"/data/new-tiles","threads":2,"geometry":"meshopt","memoryBudgetMiB":512,"srs":"EPSG:32651","origin":"500000,0,10","texturePixels":false}
```

可选字段还包括 `name`（任务显示名称；缺省或为 `out`/`terra_osgbs` 等通用目录名时自动从输入/输出路径提取项目名）、`preview`（`/api/jobs` 默认 false，`/task/create` 兼容接口默认 true；同一任务额外生成独立 `preview/` 轻量预览，主产物不变，传 `settings.preview: false` 可关闭）、`overwrite`（`/api/jobs` 默认 false，`/task/create` 兼容接口默认 true；开启时会在提交前同步清空已有非空输出目录以兼容上游重跑覆盖行为，传 `settings.overwrite: false` 可关闭；仍拒绝覆盖输入目录、根目录、符号链接及进行中任务占用的目录）、`embedTextures`（默认 false；将贴图直接内嵌在 GLB `bufferView` 中减少 HTTP 请求，`/task/create` 兼容接口默认开启并默认使用 `draco` 压缩以优化首帧加载）、`rebuildTop`（默认 false）、`topSealDistance`（重建顶层前的边界焊缝距离，0..2 米，默认 2，0 表示不焊）、`textureFormat`（默认 `original`，另支持 `uastc` / `etc1s`）、`dracoSpeed`（默认 5，支持 0/5/10）；`geometry` 另支持 `draco`。这些选项及组合明确有损，保留保真默认；Top 只新增祖先，不删除原子树。参数会持久化并进入 native 检查点身份；旧任务 Spec 缺省字段按保真默认解释，转换器版本或二进制变化的检查点仍按身份合同拒绝复用。

新客户端分别向 `/api/conversions/jobs`（格式转换）、`/api/video-frames/jobs`（视频抽帧）、`/api/photo-params/jobs`（图片补参）POST 提交或 GET 列表。路由决定工具，`type` 可省略。各工具在自己的路径下支持 `/{id}`、`/{id}/logs`、`/{id}/events` 和暂停、继续、取消、打开目录。跨工具 ID 返回 404。工作台用 `GET /api/jobs` 汇总历史。旧的 `/api/jobs` 和 `/task/create` 继续按类型投递；兼容切片请求也支持 `/api/conversions/task/create`。

三条 FIFO 独立调度。格式转换默认并行 1 个，可用逻辑 CPU 达到 4 个时为 2 个；`--max-parallel` 仅调整转换队列。视频和补参各自固定一个执行名额。转换默认每任务 1–2 个线程，内存软预算取物理内存的一半除以转换名额，每任务最多 2048 MiB。单个大文件可以超过软预算。视频限制解码、滤镜和编码各一个线程，补参逐张处理。`GET /api/config` 返回 `queueLimits` 和 `conversionDefaults`。三类任务仍需使用独立输出目录。

扁平格式的 `input` 可以是目录或索引 `.osgb`。`threads` 和 `memoryBudgetMiB` 省略或为 0 时使用上述主机默认值，`geometry` 默认为 `meshopt`，`texturePixels` 默认为 false。坐标缺省时由 native 读取 metadata。扁平格式的未知字段与无效参数返回 400。

### Codev 8.1 格式转换

原接口为 `POST /task/create`。相同的旧请求也可以直接提交到 `POST /api/conversions/jobs`。两个地址的 `options` 形式都返回 HTTP 201，以及 `id`、`name`、`state` 和 `job`；用 `GET /api/conversions/jobs/{id}` 查询进度与报告。新版地址也接受上面的扁平格式，直接返回任务对象。每个请求选用其中一种格式。

```json
{"options":{"type":"TiltModelSlicing","name":"site-01","isPublish":true,"inputPath":"D:/survey/osgb","outputPath":"D:/survey/tiles","settings":{"srs":"EPSG:32651","srsOrigin":"500000,0,10","is3DTiles1_1":true,"noLight":false,"textureFormat":"default","vertexCompressionLevel":0,"backFaceCulling":true,"isRebuildTop":true,"mandatoryDoubleSide":false,"computedNormal":false,"vertexCompress":true,"maxConcurrency":32}}}
```

`settings.srs`、`srsOrigin`、`isRebuildTop`、`textureFormat`、`vertexCompress`、`maxConcurrency`、`preview`、`overwrite` 沿用旧映射。`maxConcurrency` 设置单项转换线程数，上限为 64；省略时按主机配置分配。`isPublish`、`is3DTiles1_1`、`noLight`、`vertexCompressionLevel`、`backFaceCulling`、`mandatoryDoubleSide`、`computedNormal` 为历史透传字段，服务接收这些值，当前转换器没有逐项开关。旧 `options` 形式默认启用预览和覆盖，扁平请求默认关闭两项。

Codev 8.1 配置 `JINGGOU_URL`（服务根地址）后向 `/api/conversions/jobs` 提交，沿任务 ID 等待成功，再检查 `tileset.json`。未配置时使用原切片服务的 `/task/create` 和原来的落盘完成判定。

任务状态：queued、running、pausing、paused、succeeded、failed、canceled。暂停不是终态，只有 succeeded、failed、canceled 是终态。`succeeded` 是完整转换执行成功，不代表画质与性能验收通过。`progress.source` 为 converter，done 是 native 已处理工作项，total=0 表示未知，此时应显示处理数而不是虚构百分比。

```json
{"id":"…","state":"running","progress":{"stage":"convert","done":147,"total":0,"unit":"files","source":"converter"}}
```

暂停和继续接口无需请求体，成功返回 202 和当前任务快照；未知任务返回 404，不合法状态返回 409。只有 `/api/config` 的 `sidecar.available` 与 `sidecar.pauseResume` 均为 true 时才支持操作，否则返回 501。暂停对 pausing/paused 幂等；继续仅接受 paused。

排队暂停直接变为 paused，首次执行不传 `--resume`。运行暂停先变为 pausing，继续接收进度与日志，待 native 退出 75 且暂停报告校验通过才变为 paused；如果转换已经正常完成，则仍按成功合同判断。暂停不会取消进程 context。取消对 queued/running/pausing/paused 生效，取消后不能继续。

任务可包含管理器分配的 `checkpointDir`、`resumeRequired` 和最近一次 `pausedAt`；这些字段不能放入创建请求。已实际转换且确认暂停的任务 `resumeRequired=true`，继续时复用原任务参数与检查点。paused 的 `finishedAt` 为空；运行后暂停的 `exitCode=75` 和 `report.status=paused` 代表上一轮暂停结果，尚未启动的排队暂停没有退出码或报告。继续会清除上一轮报告与退出码。

SSE 含 state/progress/log 等通知及任务快照，连接在 paused 时保持，可以观察后续继续。日志按 seq 增量查询，继续及重启不重置序号。重启保留 paused 历史，不自动排队；queued/running/pausing 标为中断失败，不能将未确认的暂停当成有效检查点。详见 [App 暂停与续转规格](PAUSE-RESUME.md)。

预览入口为 `/viewer.html?job={id}`；带令牌部署时附加 `&token=…`。查看器对 tileset 及其派生 GLB、纹理请求使用 Bearer 头。静态界面、Cesium 脚本与 Worker 不含用户数据，不需要令牌；所有 `/api/` 接口仍要求令牌。任务非 `succeeded` 时资源接口返回 409，缺失文件或逃逸输出目录的符号链接返回 404。

## 视频抽帧

桌面、浏览器、`--headless` 使用同一队列。`GET /api/config` 的 `videoAvailable` 表示随包 FFmpeg 是否可用。通过 HTTP 或 HTTPS 向 `POST /api/video-frames/jobs` 提交以下 JSON，服务返回 `201` 和任务对象，再用 `id` 查询进度、日志、SSE 和结果。

```json
{"type":"video-frames","input":"/data/flight.mp4","output":"/data/photos","region":{"x":0.2,"y":0.1,"w":0.4,"h":0.3}}
```

`input` 和 `output` 使用服务端文件系统路径。省略 `region` 时按全画面选帧。提供选区时，坐标以显示方向下首帧的左上角为原点，按宽高的比例填写。`POST /api/video/preview` 接受 `{"input":"/data/flight.mp4"}`，返回 `width`、`height`（原片像素）和 `image`（缩略 JPEG 的 data URL）。

外部调用方也可以使用 `POST /task/create`，其响应与格式转换兼容。

```json
{"options":{"type":"video-frames","inputPath":"/data/flight.mp4","outputPath":"/data/photos"}}
```

`superResolution: true` 开启 2× 多帧超分。兼容接口使用 `options.settings.superResolution`。省略或传 `false` 时导出原尺寸照片。超分使用相同的选帧时间点，每张最多使用前后各两帧，在中心帧坐标系内配准并融合亮度细节。弱纹理、运动过快或匹配不可靠的区域只使用中心帧。融合后对亮度做三轮参考帧反投影，使放大结果按 2 × 2 像素取平均后更接近中心帧。1080p 输出为 3840 × 2160，文件名包含 `_sr2x`。超分阶段 `progress.stage=super-resolution`，成功报告的 `superResolution` 为 `true`，`fused` 为至少有一个区域采用邻帧信息的照片数，缺省为零。

`fit4K: true` 启用面向建模的 UHD 照片导出，优先于 `superResolution`。小于 3840 × 2160（竖屏 2160 × 3840）的素材先做多帧融合，再等比缩放到边界，生成 `_4k` JPEG。任一边已达到对应边界时保留原尺寸。报告包含 `fit4K: true`、实际 `width`、`height` 和融合计数。兼容接口使用 `options.settings.fit4K`。

兼容接口的可选目标框位于 `options.settings.region`。抽帧允许选择已有照片的目录，禁止 `overwrite:true`。各工具独立执行，输出目录占用检查覆盖全部工具。任务提交后，关闭页面或断开连接均可继续执行。

选帧优先保留清晰帧。如果相邻两张主帧的时间差超过 0.5 秒，且无法在缩略图上直接匹配，程序会在两者之间查找一张与前后都有匹配和位移的帧，用于多视角重建。

选帧阶段 `progress.stage=select`，`done` 是目前选中的帧数，导出阶段 `stage=export`，`total` 是待导出的照片数。暂停时保存跟踪状态与已选帧，继续后从已保存的选帧位置恢复。导出阶段暂停后会重新编码本次选定的帧。成功后的 `report` 包含 `photos`（输出目录）、`count`、`width`、`height`、`positioned`、`tracked` 和 `relative`。其中后三项分别统计带定位、按目标选区评分和仅有相对高度的照片数量。

JPEG 的经纬度来自对应时刻的定位字幕。EXIF `GPSAltitude` 和补参 POS 表的 `Z/Altitude` 优先使用字幕中的绝对高度。只有 `H` 或 `rel_alt` 时，这两个字段使用相对起飞点的高度，以便 Terra 读取完整的照片位置。此时模型的高程以起飞点为零点，任务详情会统计使用该基准的照片数。DJI XMP 分别用 `AbsoluteAltitude` 和 `RelativeAltitude` 记录字幕实际提供的高度。字幕缺少两种高度时，高程留空。

## Photo metadata preparation

Desktop and HTTP(S) clients share the photo preparation queue. Check `sidecar.photoParams` in `GET /api/config` before submitting a job to `POST /api/photo-params/jobs`. Supply a source photo directory and a separate output directory that is empty or does not yet exist. Both paths must be accessible to the server.

```json
{"type":"photo-params","input":"D:/flight/originals","output":"D:/flight/prepared","forceGimbal":false}
```

Clients using `POST /task/create` can set `options.type` to `photo-params`, provide `options.inputPath` and `options.outputPath`, and optionally set `options.settings.forceGimbal`. Both endpoints return HTTP 201 and a job ID. Poll `GET /api/jobs/{id}` until the job succeeds before consuming the report. Queued jobs can be paused and running jobs can be canceled. The output directory is published after the batch completes.

The native processor reads JPG, JPEG, and MPO files recursively. By default, it checks the first photo in sorted order for supported camera metadata, flight attitude, and three zero gimbal angles to decide whether to apply corrections to the batch. `forceGimbal` bypasses the first-photo check. Each photo still requires supported attitude metadata. Existing nonzero angles are preserved. Missing or zero pitch defaults to −90°, roll to 0°, and yaw to flight yaw when available, otherwise 0°.

The successful job report contains `photos`, the prepared photo directory with its source hierarchy preserved, `posCsvPath`, the WGS84 `POS_residual_of_camera.csv`, and `reportPath`, the per-photo `uav-report.json`. `summary.compensated` counts photos whose gimbal fields were written. To prepare video for reconstruction, submit a `video-frames` job first, pass its photo directory to `photo-params`, then pass the prepared photos to the reconstruction worker.

App/native 的事件、取消和分发合同见 [NATIVE-CONTRACT](NATIVE-CONTRACT.md)。
