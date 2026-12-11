# 更新日志

## 0.6.35

- Report Terra SfM error 2012 when the mission has left the queue with an undefined 3D status and its current SDK log ends with all reconstructed images removed.
- For new Codev submissions of up to five photos at the head of the queue, observe the first 45 seconds for a failure. HTTP 502 lets existing Windows workers report failure before they begin waiting for model files. Larger batches and missions queued behind other work receive their usual receipt immediately.

## 0.6.34

- Bundle the DJI Terra 5.0.2 connector in the Windows build. Jinggou reports **Connected** when DJI Terra is running in the same Windows session, and the takeover switch creates the mission, imports photos and starts reconstruction through Terra's own Node runtime without mouse, keyboard or window focus.
- Connection checks only look for the running Terra process, so status polling never attaches to Terra or changes the current project.
- Stop hashing every photo before a Terra submission. A retry reuses the same-name mission while Terra still has it queued, reconstructing or reconstructed, and creates the next numbered mission otherwise. Large photo batches no longer delay submission.
- Show each Terra Link run's status badge right after the task name.

## 0.6.32

**DJI Terra availability.** The packaged app displays **Disconnected** on a real workstation. Live reconstruction requires a local DJI Terra connector, which is still pending. The codev submission and reconnection tests used a simulated workstation.

- Show connection status beside the Terra takeover switch. Enabling the switch requires a successful connection check. Losing the connection pauses submissions and preserves the operator’s choice.
- Restore codev’s `POST /api/terra-link/terra` submission and mission lookup endpoints. Recheck the connection and the switch before accepting work, and use the photo batch and mission identity to recognize retries.
- Keep keyboard focus on the switch after saving and ignore stale status responses when the operator changes the setting.

## 0.6.31

- Retire automatic DJI Terra control on Windows. Use DJI Terra directly to start reconstruction. Terra Link continues to record workflow events, run durations, and webhook alerts.

- Deliver every log line and the final state in job event streams: replay beyond the first 5,000 lines and recover notifications dropped for slow clients.
- Keep conversions from hanging when the native converter writes an oversized line, and release job log files once a job ends.
- Show notifications on every page and above open dialogs, confirm cancellation in an in-app dialog, and explain unreachable or non-JSON service errors.
- Keep keyboard focus and log scroll position while the job list and log refresh; open job details from the keyboard and pause background polling while the window is hidden.
- Derive the output folder from each new input so a remembered output folder is not reused by accident.

## 0.6.30

- Show elapsed time for each Terra Link run and preserve its final duration across restarts and late status reports.
- Verify the photo batch and mission identity before reusing a Terra project. Recover interrupted imports under a new project name and return the actual mission name and directory to the client.
- Keep tracking an accepted reconstruction when navigation back to the home page fails. Ignore late status updates from a mission that the run no longer follows.

## 0.6.29

- Open the local DJI Terra 5.0.2 interface to third-party clients. Track standalone submissions and display each client’s declared workflow alongside the four Terra stages.
- Deliver errors and test events as JSON webhooks and keep existing Feishu and Lark robot URLs working.
- Choose 1, 7 or 30 days of artifact retention. Scheduled and confirmed manual cleanup both use the saved period for frames, prepared photos, reports and conversion outputs.
- Recover the Terra home page after an informational error, restore relative frame heights for reconstruction and repair variable-length DJI XMP and MPO metadata.

## 0.6.28

- Rework Terra Link around a minimal codev hook: codev reports nodes through decorators on its existing step functions and an end event, so its modeling script only gains a few lines.
- Track DJI Terra reconstruction in Jinggou after submission, update the reconstruct node with progress, and alert the configured webhook when reconstruction fails, stops or the mission disappears.
- Split the Terra Link topology into photo download, video frames, photo preparation, photo count check, Terra steps, model upload, frame publishing, result writeback, 3D Tiles conversion, upload and writeback.

## 0.6.27

- Keep video-relative heights in DJI XMP and write EXIF GPS altitude only when telemetry supplies an absolute height.
- Keep an intermediate video frame when it matches both sides of a gap between selected views.
- Start FFmpeg in the background on Windows without opening a console window.
- Show artifact retention and manual cleanup separately in Settings, with an in-app confirmation and cleanup results.
- Add Terra Link under Tools: a switch lets codev hand DJI Terra operations to Jinggou, which creates the mission, imports photos and starts reconstruction in the background without the desktop. The page shows each codev task's node topology and pushes codev error cards to a configured Feishu webhook.

## 0.6.25

- Refine upscaled JPEG luminance with three reference-frame back-projection passes after multi-frame fusion.
- Support aspect-preserving UHD JPEG export with `fit4K`, retaining the original dimensions for footage already at the UHD boundary.

## 0.6.24

- Ship the three tool-specific job lists and their header creation buttons together with sparse orthophoto rendering.
- Clean registered job outputs from Settings or automatically on startup and every 24 hours after seven days of retention.

## 0.6.23

- Skip rasterization of empty orthophoto tiles in widely separated surveys while preserving the full extent, resolution, and pixel values.

## 0.6.22

- Generate and trust the local HTTPS service certificate automatically. The settings page includes an HTTPS switch and a connection test.
- Store application data under `uav-tools`. On first launch, migrate existing history, logs and checkpoints while retaining the original directory as a backup.

- Open each tool in its own task list and create a job from its header. The workbench shows the combined history.
- Run conversion, video frame extraction, and photo metadata preparation in independent queues with dedicated HTTP(S) routes. Apply host-aware conversion thread and memory defaults and bound video codec concurrency.

## 0.6.21

- Prepare photo metadata from the desktop or over HTTP(S). Jobs read JPEG and MPO files, apply eligible gimbal corrections, and save the prepared photos in a separate directory.
- Export a WGS84 camera position CSV and a per-photo JSON report. Frame extraction and photo preparation can run in sequence before reconstruction.

## 0.6.20

- Let the full-detail viewer follow the display refresh rate during camera movement and render on demand at rest. Existing tilesets can use the updated viewer immediately.
- Reveal the first drawable tile while finer tiles are loading. Once the camera settles, blend the parent view into newly visible detail over 180 ms. The lightweight preview prioritizes visible detail when the tile cache reaches its limit.
- Write compact entry manifests for full-detail and lightweight tilesets. Add diagnostics for parent-to-child replacement costs, time to visual detail, and frame intervals during the first zoom.

## 0.6.19

- Extract full-resolution JPEGs from MP4 videos in the new Video Frame Extraction tool. Preview the source resolution, optionally select a region to track, and retain frame timestamps and available DJI subtitle positioning.
- Enable optional 2× multi-frame super-resolution to combine locally aligned luminance samples from up to four neighboring frames. Unmatched regions use center-frame interpolation. A 1920 × 1080 source produces 3840 × 2160 photos.
- Submit extraction jobs from the desktop or over HTTP(S). Extraction and format conversion share a queue with progress, logs, pause, resume, and cancellation. Both platform packages include FFmpeg.

## 0.6.18

- Eliminated multi-threaded global locale lock contention and string allocations in Draco compression and coverage verification by replacing `std::ostringstream` / `std::multiset<std::string>` with compact integer quantized keys and canonical face tuples.
- Replaced O(M^3) MaxRects atlas packing in `--rebuild-top` with bounded Skyline Bottom-Left packing, parallelized BVH texture baking with near-first traversal, and removed quadratic seed lookups and heap churn during top-level chart extraction and QEM simplification.
- Parallelized per-file tileset manifest writing and batched checkpoint ledger (`state.json`) flushes outside the entry write path while preserving crash-consistency and resume verification.
- Reused per-worker PROJ contexts across orthophoto strip decodes to eliminate SQLite lock contention and added a direct pixel-sampling fast path for uncompressed 8-bit RGB/RGBA/BGR/BGRA textures.

## 0.6.17

- Export orthophotos at 2 cm per pixel for surveys up to 300 m across and 5 cm for larger surveys. Override the grid spacing with `--ortho-resolution` (0.005 to 1.0 metres per pixel).
- Smooth silhouette edges with 2×2 supersampling and alpha-weighted color. Store large images in 256×256 tiles with lossless Deflate compression and horizontal prediction.
- Embed the engineering coordinate system in model-local GeoTIFFs so standalone files retain their metre units.

## 0.6.16

- Parallelized OSGB-to-3D-Tiles conversion across all reachable `PagedLOD` tiles with a bounded worker pool instead of limiting concurrency to top-level root entrypoints, eliminating single-threaded bottlenecks on single-index (`Block.osgb`) and few-block surveys while preserving deterministic output and memory-budget gating.
- Restored full configured thread concurrency for overview reconstruction (`--rebuild-top`) and parallelized startup checkpoint input scanning, pre-publish GLB output validation, and checkpoint asset verification.
- Increased default orthophoto memory budget to 512 MiB when `--memory-budget 0` is set, and parallelized leaf mesh scanning and uncached strip decoding with thread-local PROJ contexts to avoid repeated single-threaded OSGB decoding while keeping pixel-identical GeoTIFF output.

## 0.6.15

- Orthophoto GeoTIFFs now use horizontal differencing with lossless Deflate compression. On a 1,006-file survey, the TIFF shrank from 152.35 MiB to 95.77 MiB with identical RGBA pixels, 5 cm grid, and georeferencing. Savings vary with image content.

## 0.6.14

- Orthophoto rendering now uses the configured conversion threads to process separate rows. A bounded cache reuses projected vertices, mesh attributes, and textures across raster bands.
- Wide, sparse orthophotos export faster by reusing compressed TIFF strips for consecutive identical rows. The raster retains its 5 cm resolution and georeferencing.

## 0.6.13

- The desktop updater downloads public GitHub releases anonymously on both platforms.

- Successful conversions now place the orthophoto TIFF, world file (TFW), and projection file (PRJ) together in `orthophoto/`. The conversion report includes their relative paths.
- A raster export error is recorded separately so a validated 3D Tiles output can still be delivered. Open the orthophoto action in the task list to inspect raster details or the export error.
- The app runs two conversions concurrently by default on hosts with at least four available logical CPUs. Use `--max-parallel` to set a different limit. Concurrent jobs reserve their output directories.

## 0.6.11

- Export full-model orthophotos as `orthophoto.tif` with lossless RGBA pixels on a 5 cm grid. Georeferenced models use GeoTIFF 1.1 in WGS 84 UTM or UPS, with the projection and pixel placement embedded in the file.
- Preserve model-local coordinates for unreferenced inputs and select BigTIFF for large rasters. The conversion report now identifies the raster CRS and its upper-left pixel edge.

## 0.6.10

- Every OSGB conversion now writes a north-up `orthophoto.png` next to `tileset.json`, using the finest source meshes at 5 cm per pixel across the full model extent.
- The conversion report records the image dimensions, upper-left pixel edge and local-to-ECEF transform for geographic cropping. The image is written in bands to limit memory use.

## 0.6.9

- Selecting a project folder now follows its OSGB paging index, preserving coarse geometry and tile placement. Select `Data/` directly to convert all independent blocks.
- Fixed blank areas in distant Cesium views by linking drawable tiles across empty index levels. Zooming in still selects the original detail tiles.
- Rebuilt overview tiles now preserve material tint, opacity, and texture orientation. They also support the same vertex color and UV formats as the source tile exporter, including 16-bit colors.
- Conversion can now pause and resume when a disabled texture references a missing file. If a drawable uses the missing texture, the error identifies the affected OSGB file.

## 0.6.8

- Skip empty `osg::Geometry` nodes (zero vertices or no drawable indices) and empty leaf OSGB tiles during conversion and lightweight preview generation instead of aborting the whole task, while still failing explicitly when the entire input contains no valid geometry.
- Support non-georeferenced local coordinate systems (`SRS=LOCAL` and `LOCAL_CS[...]`) by preserving original metric local coordinates without PROJ distortion and anchoring the tileset root on the `(0, 0, 0)` ENU tangent frame for Cesium compatibility.

## 0.6.7

- New tilesets and GLBs, including lightweight previews, now identify their generator as `uav tools v0.6.7`.
- The converter reads its release version from `app/mygo.json` at build time. The 3D Tiles and glTF format versions, geometry, and texture encoding are unchanged.

## 0.6.6

- **国内自动更新加速**：桌面端内置更新源新增中国大陆网络自动检测（探测 `ipip` / Cloudflare trace / 国内连通性并缓存结果），处于中国大陆时自动并发竞速实测可用的 GitHub 加速代理（如 `gh-proxy.com`、`ghfast.top`、`gh-proxy.org` 等），过滤 HTML 限流页并在资产下载失败时自动切换节点或回退 GitHub 直连；第三方代理全程不携带任何 GitHub 令牌，且支持通过 `OSGB_TILES_UPDATE_PROXY` 自定义代理或设为 `off` 禁用。
- **智能识别任务项目名**：修复大疆智图 / RPA 等复用 `.../项目名/models/pc/0/terra_osgbs/out` 路径时任务列表与详情弹窗统一显示 `out` 的问题；后端与前端自动跳过 `out`、`terra_osgbs`、`models`、`pc`、`0` 等通用目录层级提取真实项目名（如 `11月23号项目2_9688`），并同步回写 `/task/create` 响应 `name`。

## 0.6.5

- `/task/create` 切片兼容接口默认允许清空并覆盖已有非空输出目录（`overwrite: true`，显式传 `settings.overwrite: false` 可关闭），兼容大疆智图 / RPA 上游重跑同一任务并复用原 `out` 输出目录的场景，避免因残留旧成果触发 `400` 创建失败。
- 覆盖清理在任务创建返回 `201` 前同步完成，防止上游轮询 `tileset.json` 时误读旧成果；同时内置路径安全防护，严格拒绝覆盖输入目录、父目录、根目录、符号链接或正被进行中任务占用的输出目录。

## 0.6.4

- `/task/create` 切片兼容接口（大疆智图 / RPA 接力）默认开启轻量预览（`preview: true`，显式传 `settings.preview: false` 可关闭），转换完成后与主 `tileset.json` 一同原子发布 `preview/`（含 `preview/tileset.json`），确保打包上传与桌面端均可直接打开轻量预览。
- 优化首帧加载保障：主入口 `tileset.json` 与轻量预览 `preview/tileset.json` 的空容器根节点统一保证 `geometricError >= 2000`，确保任意初始视距下首帧立即细化到首个有效内容层。
- 优化多块模型 `--rebuild-top` + `--embed-textures` 首帧体积：不透明顶层烘焙图集自动以 JPEG 编码内嵌（含透明通道时自动回退无损 PNG），大幅缩减首帧顶层瓦片大小。

## 0.6.3

- 新增 `--embed-textures`（`embedTextures`）选项，将原始 JPEG/PNG 或 KTX2 贴图直接内嵌到 GLB `bufferView` 中（同时兼容 Draco 几何压缩），消除首帧加载时的二次串行外置贴图 HTTP 请求，请求数减少约 75% 且零画质损失。
- `/task/create` 切片兼容接口默认启用 `Draco` 几何压缩 + `GLB` 内嵌原始贴图，显著降低单瓦片体积与网络往返，大幅提升 Cesium 首帧加载速度与交互流畅度。

## 0.6.2

- 内置 `42225` 切片兼容服务支持同端口自动识别明文 `HTTP` 与 `HTTPS`（首字节 TLS 嗅探），兼容原有发送 `http://<IP>:42225/task/create` 的 RPA / GISBox 调用脚本，无需修改调用方协议。

## 0.6.1

- 修复 Windows 桌面端启动及执行转换任务时弹出 `bin\osgb-tiles.exe` 黑色控制台窗口的问题（为子进程启用 `CREATE_NO_WINDOW` 隐藏控制台，独立命令行调用不受影响）。
- 修复 Windows 下检查点工作目录（`C:\Users\...\AppData\Roaming\...`）与输出目录（如 `E:\...`）跨盘符发布时因目录跨卷移动报 `Access is denied` 失败的问题，并增加目录占用/尾斜杠路径容错发布逻辑。
- 强化应用内签名热更新：在侧边栏与“运行环境”页展示更新状态与快捷检查入口，并在重启动作触发前释放本机数据目录锁与 `42225` HTTPS 监听端口。

## 0.6.0

- 桌面应用（Windows `.exe` / macOS `.app`）双击启动后自动开启内置 HTTPS 兼容服务（`https://0.0.0.0:42225/task/create`），无需额外命令行脚本。
- 新增基于 Ed25519 签名验证的应用内自动更新功能，并支持通过嵌入式只读 GitHub 令牌读取 Release 清单与更新包。
- “运行环境”页面新增 HTTPS 兼容服务监听状态显示及“检查更新”按钮。
- 修复简体中文 Windows 路径下转换器因代码页导致的启动失败问题，并嵌入 UTF-8 `activeCodePage` 清单。
