# OPENwebKTV · OwK（Go 重构版）

基于 Go 的局域网 KTV 系统重构骨架：服务端统一编排播放状态，并提前把 **MV + 逐字歌词 + 二维码** 合成成一个完整 MP4；片头改由 MV 端用 HTML/CSS 布局实时绘制。

> 当前阶段：搜索与 MV 已接入 B 站免登录接口（参考 vidlink：非签名搜索/取流，失败回退 WBI 签名；MV 限 720P 及以下、H.264 优先）；歌词以**网易云音乐**为主力（YRC 逐字优先，LRC 逐行兜底，多候选分别成卡片），并接入 **LRCLIB**（行级）、**AMLL TTML DB**（逐字补充）与 **酷狗 KRC**（逐字）；按 B 站 BV 号 + 分P落盘缓存（`data/lyrics/<bvid>-p<N>.json`）。

> **许可证与内容声明**
> 本项目源代码以 AGPL-3.0 授权。运行中获取的视频、歌词等第三方内容版权归原作者所有。
> 本项目不对外托管或分发上述内容，不提供、也不会提供公网 demo、在线演示或官方托管服务。合成输出仅供个人/局域网非商业使用，禁止倒卖。
> 详见 [DISCLAIMER.md](DISCLAIMER.md)、[EULA.md](EULA.md) 与 [NOTICE](NOTICE)；页面内可查看 `/legal`。

## 运行

依赖：

- Go 1.24+
- ffmpeg / ffprobe 7.x（含 libx264、aac、libass）；若位于程序同目录的 `bin/ffmpeg`、`bin/ffprobe`，程序会优先使用；否则再查找 `PATH` 中的同名命令
- 中文字体（默认查找 Noto Sans CJK，可用 `OWK_FONT_FILE` 指定）

本项目不提供、也不会提供公网 demo、在线演示或官方托管服务。GitHub Releases 提供由 GitHub Actions 编译的各平台静态二进制与 Android TV APK，也可以自行构建。默认构建会关闭 cgo，生成静态 Go 可执行文件：

```bash
CGO_ENABLED=0 go build -trimpath -o owk .
# 或
make build
./owk
```

也可以 `CGO_ENABLED=0 go run .`。

### 预编译版本

推送 `v*` 标签后，[GitHub Actions](.github/workflows/release.yml) 会自动运行测试、编译各平台程序并发布 [GitHub Release](https://github.com/wzmwayne/OPENwebKTV/releases/latest)：

- 服务端静态二进制：`linux/amd64`、`linux/arm64`、`linux/armv7`、`darwin/amd64`、`darwin/arm64`、`windows/amd64`、`windows/arm64`；
- Android TV APK：`OpenWebKTV-TV.apk`（debug 签名，可直接 sideload）；
- `SHA256SUMS` 校验文件。

发布包不包含 ffmpeg/ffprobe，运行时仍需自行安装或通过 `OWK_FFMPEG` / `OWK_FFPROBE` 指定；中文字体同样需要自备或通过 `OWK_FONT_FILE` 指定。

默认启动在 `:6780`：

- MV 端：`http://<lan-ip>:6780/mv/`
- 控制端：`http://<lan-ip>:6780/mobile/`（视频右上角二维码也指向这里）
- 健康检查：`/healthz`

两个前端页面、法律页面与 noll-ui 样式通过 `go:embed` 嵌入二进制；Go 程序默认关闭 cgo 静态构建；片头由 MV 页面按歌曲与当前播放列表用 HTML/CSS 绘制，不再由 ffmpeg 生成或烧录；片尾已取消。

### 快速部署（Release 二进制）

1. 从 [Releases](https://github.com/wzmwayne/OPENwebKTV/releases/latest) 下载对应平台的单个可执行文件，并赋予执行权限。例如 Linux x86_64：

```bash
curl -LO https://github.com/wzmwayne/OPENwebKTV/releases/latest/download/owk-linux-amd64
chmod +x owk-linux-amd64
mv owk-linux-amd64 owk
```

同一 Release 还提供 `owk-linux-arm64`、`owk-linux-armv7`、`owk-darwin-amd64`、`owk-darwin-arm64`、`owk-windows-amd64.exe`、`owk-windows-arm64.exe`、`OpenWebKTV-TV.apk` 与 `SHA256SUMS`。校验示例：

```bash
curl -LO https://github.com/wzmwayne/OPENwebKTV/releases/latest/download/SHA256SUMS
sha256sum -c --ignore-missing SHA256SUMS
```

2. 准备运行依赖（发布包不包含）：

- `ffmpeg` / `ffprobe` 7.x，含 libx264、aac、libass。可安装系统版本，也可把二进制放到程序同目录的 `bin/ffmpeg`、`bin/ffprobe`（Windows 为 `bin\ffmpeg.exe`、`bin\ffprobe.exe`）；显式设置 `OWK_FFMPEG` / `OWK_FFPROBE` 后优先使用环境变量；
- 中文字体。Debian/Ubuntu 可执行 `sudo apt install fonts-noto-cjk`；默认查找 Noto Sans CJK，也可用 `OWK_FONT_FILE` 指定字体文件；
- 服务器需要能访问 B 站、网易云、LRCLIB、酷狗等外部接口，用于搜索、下载 MV 和获取歌词。

3. 在程序所在目录启动服务端。`OWK_PUBLIC_URL` 必须是手机和电视能够访问到的服务器局域网地址：

```bash
OWK_PUBLIC_URL=http://192.168.1.10:6780 ./owk
```

- 默认监听 `:6780`，数据写入当前目录的 `data/`；
- 修改端口时同时修改 `OWK_ADDR` 和 `OWK_PUBLIC_URL`，例如 `OWK_ADDR=:8080 OWK_PUBLIC_URL=http://192.168.1.10:8080 ./owk`；
- 防火墙/路由器需要允许局域网设备访问该 TCP 端口；服务端无鉴权，只建议在局域网使用，不要直接暴露到公网；
- 如从其他目录启动可执行文件，请用 `OWK_FFMPEG` / `OWK_FFPROBE` 指定 ffmpeg 路径，或用 `OWK_DATA` 指定数据目录。

需要后台运行时可用 systemd（用户、路径和 IP 按实际修改）：

```ini
[Unit]
Description=OPENwebKTV
After=network-online.target
Wants=network-online.target

[Service]
User=openwebktv
WorkingDirectory=/opt/openwebktv
Environment=OWK_PUBLIC_URL=http://192.168.1.10:6780
ExecStart=/opt/openwebktv/owk
Restart=on-failure

[Install]
WantedBy=multi-user.target
```

### 使用

1. **电视/MV 端**：在电视浏览器打开 `http://<服务器IP>:6780/mv/`，或安装 Release 中的 Android TV APK：

   ```bash
   adb install -r OpenWebKTV-TV.apk
   ```

   APK 会自动扫描同一 `/24` 局域网内默认端口 `6780` 的服务端；选中服务端后按遥控器 OK 打开该服务的 `/mv/`。客户端只扫描默认端口。
2. **手机控制端**：手机与服务器连接同一局域网，打开 `http://<服务器IP>:6780/mobile/`，或扫描 MV 空闲页/片头上的二维码。首次使用需要勾选同意 EULA 与免责声明；每个手机浏览器（每个 Cookie 编号）分别同意。
3. **点歌**：在手机搜索、打开歌曲，确认歌词来源/偏移后加入播放列表。搜索、MV 下载、歌词获取和合成均由服务端完成；合成并发为 1，前 3 首会自动预处理。
4. **播放**：TV 端先显示 HTML 片头（默认 10 秒，`OWK_INTRO_SEC` 可调），结束后播放 MV；手机控制端可播放/暂停、切歌和 seek。若浏览器拦截自动播放，在 TV 上按回车/OK/方向键或点击屏幕。
5. 前端法律页面为 `/legal`；Android TV 应用说明见 [android-tv/README.md](android-tv/README.md)。

三个页面入口：

- MV 端：`http://<服务器IP>:6780/mv/`
- 控制端：`http://<服务器IP>:6780/mobile/`
- 健康检查：`http://<服务器IP>:6780/healthz`

### 环境变量

| 变量 | 默认 | 说明 |
|---|---|---|
| `OWK_ADDR` | `:6780` | 监听地址 |
| `OWK_PUBLIC_URL` | `http://<局域网IP>:<端口>` | 二维码里编码的对外地址；手机扫码访问用 |
| `OWK_DATA` | `data` | 状态与媒体目录 |
| `OWK_FFMPEG` / `OWK_FFPROBE` | 优先 `./bin/ffmpeg` / `./bin/ffprobe`，否则 `PATH` | 可执行文件路径；显式设置后不再自动查找 |
| `OWK_FONT_FILE` | 自动探测 Noto CJK | ffmpeg drawtext 字体文件 |
| `OWK_ASS_FONT` | `Noto Sans CJK SC` | 歌词 ASS 字体名 |
| `OWK_WIDTH` / `OWK_HEIGHT` / `OWK_FPS` | `1280` / `720` / `30` | 成片规格（其他尺寸的 MV 会等比缩放并居中补黑边到 720p） |
| `OWK_INTRO_SEC` | `10` | MV 端 HTML 片头时长（秒，默认 10）；展示 EULA/免责声明摘要与“请暂停阅读” |
| `OWK_VIDEO_ENCODER` | `auto` | 视频编码器：自动探测 NVENC/QSV/AMF/VAAPI，失败回退 `libx264`；选择 VAAPI 时同时启用硬件解码与硬件编码；也可强制 `libx264` 或指定编码器 |
| `OWK_VAAPI_DEVICE` | 自动扫描 | VAAPI 设备，例如 `/dev/dri/card0`；默认优先扫描 `/dev/dri/card*` 再扫描 `renderD*` |
| `OWK_VAAPI_DRIVER` | 自动尝试 | libva 驱动，例如 `i965`、`iHD`；默认依次尝试现有环境、`i965`、`iHD`、libva 自动选择 |
| `OWK_MV_SOURCE` | `bilibili` | 当前仅支持 `bilibili`（B 站免登录 720P 解析：DASH 选择 ≤720P、H.264 优先，非签名接口失败回退 WBI） |
| `OWK_SEARCH_SOURCE` | `bilibili` | 当前仅支持 `bilibili`（B 站搜索接口，非签名失败回退 WBI） |
| `OWK_LYRIC_SOURCE` | `netease` | `netease`（默认聚合：按 BV 缓存后查网易云 YRC/LRC、LRCLIB、酷狗 KRC，网易云无逐字时补 AMLL TTML）或 `none` |

## 架构

```
浏览器 MV 端  <--WS /ws/mv-------->  Go 服务端（唯一状态机）
浏览器 控制端 × N <--WS /ws/mobile-->  │
                                    ├─ Core：播放列表/当前播放/PlayerView/每个控制端的 CtlState
                                    ├─ Media：ffmpeg 预处理与合成队列（合成并发 1）
                                    ├─ catalog：歌曲目录/歌词源/排序
                                    └─ data/state.json（持久化） + data/media/（成品视频）
```

### MV 端（`/mv/`）

只做四件事：

1. 通过 `/ws/mv` 接收服务端指令（`load` / `play` / `pause` / `seek` / `unload`）并操作一个全屏 `<video>`。
2. 服务端合成并播放的是**单个 MV MP4**（`/media/final/<songId>.mp4`，不含片头）；页面只在视频播放前用 HTML/CSS 绘制片头，不叠加歌词/二维码。
3. 每 ~250ms 向服务端上报时间、播放/暂停、是否被自动播放策略拦截；播完上报 `ended`。
4. 浏览器阻止自动播放时提示：**按 回车 / OK / 任意方向键 / 点击屏幕** 开始播放，然后继续 `video.play()`。
5. 连接状态：服务端离线时全屏红色提示并自动重连；空闲时显示控制端二维码（`/qr/mobile.png`）、醒目源码地址与运行时内容版权声明，并链接 `/legal`；没有控制端连接时顶部提示扫码；控制端连接数变化由服务端通过 `ctl_status` 实时推送。

### 控制端（`/mobile/`）

- 首次访问 `/mobile/` 时服务端下发 `owk_cid` Cookie 并分配递增编号（控制端 #1、#2 …）；Cookie->编号映射持久化在 `data/state.json`，重启后仍是同一个控制端。
- **每个控制端首次使用前必须勾选同意 EULA 与免责声明**；同意状态按控制端编号持久化，其他控制端仍需各自同意。
- 每个控制端通过独立 WebSocket 长连接（`/ws/mobile`）接收服务端下发的完整状态；**页面本身不维护应用状态机**：Tab、搜索词、结果、打开的歌曲、歌词预览选择、播放控制全部是发事件给服务端，由服务端更新状态再推送回来。
- 三个 Tab：
  - **搜索**：搜索栏实时搜索（默认走 B 站搜索，服务端异步请求，搜索中会显示状态）；空查询显示点过的歌曲/历史。**“点过”= 本地真实存在已合成的成片缓存**（打开详情不再算点过）；“点过”的歌曲会在匹配结果中置顶（最近合成在前）；成片处理完成后，已打开的搜索结果会自动刷新置顶标记，点击置顶卡片直接加入播放队列，点“详情”进入歌曲页。真实 B 站结果只有元信息（标题/UP 主/时长），点开详情后由服务端获取分P信息并下载所选分P的 720P 原始 MV；多P视频打开前搜索结果显示的是合计时长，打开后按所选分P修正。
  - **歌曲详情**：上方是 MV 预览（原始 MV，本地播放，处理中显示下载百分比）；B 站多 P 视频会显示「分P」下拉框（`P1 · Shed A Light原版 · 03:18` 等），默认 P1；切换分P后更新时长、重下对应分P原始 MV、按新时长重取歌词并重合成；下方每个歌词来源都有独立卡片，卡片内直接显示该来源解析后的动态滚动歌词（**预览只用于核对歌词，不使用左右/交替排版**：当前句与下一句按正常顺序左对齐堆叠，普通字号 1rem，无动画；逐词高亮仍跟随上方 MV 时间轴），所有来源同时显示便于直接对比；一个来源可匹配出多首候选歌词，各自成卡片；每张卡片可“使用此歌词”（全局生效）、点击“手动调整”展开该来源的前/后偏移控制（滑块 ±20s，步进 0.1s；-0.5s / -0.1s / +0.1s / +0.5s 高精度按钮），也可“自动选择最优”；**刷新按钮位于“自动选择最优”左侧**，用于清除当前 BV+分P歌词缓存、清空卡片并重新获取（成功后强制重合成）；歌词来源列表最底部有一个**无歌词**可选卡片，可手动选择按“无歌词”合成成片（不烧录歌词），点击“自动选择最优”或任一歌词卡片可恢复。
  - **播放列表**：展示队列、当前播放项、每首歌的预处理状态（排队中/获取歌词/下载/合成等阶段）；**只有正在处理的歌曲显示进度条与百分比**，已完成（已有成片）或仅排队等待的歌曲不显示进度条。**当前歌曲在播放结束或被切歌（下一首/上一首/点击其他歌）时会自动从播放列表移除**（重播当前歌不移除）；点击队列中靠后的歌曲时，被跳过的前置歌曲也会一并移除，使被选中的歌曲成为队首。
  - **多个 MV 端**：服务端维护唯一权威播放进度，只接受当前主 MV 端的进度上报；被浏览器拦截等待按键的 MV 不会把进度拉回 0。其余 MV 端自动按服务端进度同步，主 MV 端失效或被拦截时自动切换到可播放的 MV 端。
  - **控制**：当前歌曲、进度条（可拖动 seek，时间轴是包含 HTML 片头的总播放时间轴）、上一首/播放暂停/下一首；**准备中时显示阶段与进度条**；MV 未连接或等待按键时会有提示；MV 端离线会通知所有控制端并在页面顶部持续提示。

### 歌词来源与自动选择

每个歌词来源包含来源名、行级/逐字时间轴、整体偏移 `offsetMs`。排序规则：

1. 有按字时间轴（word）优先于逐行（line）；
2. 按与 MV 的**时间差**（歌词结束时间与 MV 时长之差）从小到大；
3. 再按同一来源多个匹配候选的匹配优先级 `Priority`（歌名/艺人/版本/时长越匹配越小，越优先）；
4. 再按偏移绝对值；
5. 再按 ID 稳定排序。

默认使用自动最优；**歌词来源卡片在首次排序完成后顺序固定**：之后手动调整偏移只更新时间差等数据，不改变卡片顺序/序号。**自动最优一旦决定也固定下来**：之后手动调整偏移改变时间差都不会重新改变自动最优（除非刷新歌词/切换分P/自动来源失效）。控制端显式选择某个来源后按歌曲全局保存，所有控制端/成片共享，并立刻使该歌曲的成片失效并重新合成（若正在播放这首歌，新成片就绪后会按当前位置热加载）；清空显式选择后恢复之前固定的自动最优；也可显式选择“无歌词”。

- **自动分词**：没有逐字时间轴的歌词行会经过 `SegmentText` 自动分词（内置常用词词典 + 最少词数动态规划，最长词优先；未命中的字自动退化为单字），再按字数比例分配逐词时长。
- **手动偏移**：每个歌词来源可单独点击“手动调整”：
  - 滑块范围 `-20s ~ +20s`，步进 `0.1s`；
  - 高精度按钮 `-0.5s` / `-0.1s` / `+0.1s` / `+0.5s`；
  - **还原偏移**按钮：清空该来源的手动偏移（恢复原始 `offsetMs`），无手动偏移时禁用；
  - 正值延后歌词、负值提前歌词，叠加在该来源原始 `offsetMs` 上，按歌曲 + 来源保存到 `data/state.json` 的 `lyricOffsets`；
  - 只影响该来源：预览立即按新时间显示；如果它是当前使用/自动最优来源，或调整后自动选择发生变化，会立即使成片失效并重新合成。
- **分P与时长说明**：B 站搜索结果里的时长是多P视频的**合计时长**；打开详情后会先获取分P列表，再以所选分P的时长为准（如 `Shed A Light` 该视频共 13P、合计 54:11，P1 原版 3:18，P2 Acoustic 3:16）。歌词缓存、原始 MV 与成片都按当前分P重新处理；时差按所选分P时长计算。时差超过 60 秒时卡片会同时显示视频时长，方便识别。

### 预处理与合成

- HTML 片头和 MV 画面均叠加水印：左下角 `github:wzmwayne/OPENwebKTV`，左上角 `请勿二次分发`；HTML 片头额外显示 EULA / NOTICE / 免责声明摘要和“请暂停阅读以上声明”。
- 播放列表变化时，自动预处理**前 3 首**（`ensureTopLocked`），合成并发上限 **1**：生成/下载原始 MV -> 合成（缩放居中 720p + 缩小歌词烧录 + 半透明二维码，结果缓存到 `data/media/comp/<songId>.mp4`）-> 产出 `data/media/final/<songId>.mp4`。阶段与进度范围：**元数据准备 0-15%**（包含原始 MV 下载/准备与歌词字幕准备；原始 MV 下载本身映射到 0-12%，阶段显示为“元数据准备 · 下载视频流”等子步骤）、**合成歌词与画面 15-99%**、**完成 100%**。真正只在等待并发槽时显示“排队中”；原始 MV 正在下载时仍显示实际下载子阶段，即使最终成片任务尚未轮到。控制端控制页在准备中显示阶段与进度条，播放列表只为正在处理的歌曲显示进度条。成片任务严格按进入队列的顺序串行执行，避免后加入的歌曲抢占工作槽。
- **播放列表变化时的成片更新**：成片只依赖歌曲本身及所选歌词来源，不再依赖播放列表上下文；播放列表变化不会触发正在播放或已缓存歌曲重新合成，也不会热加载当前播放。HTML 片头由 MV 端每次加载歌曲时读取当前播放列表重新绘制，因此列表变化后下一首的片头会自动使用新列表。
- **HTML 片头（无片尾）**：片头默认 10 秒（`OWK_INTRO_SEC`），由 MV 页面在视频播放前用 HTML/CSS 布局绘制，显示“当前播放”歌名 + 播放列表前 5 首、右上角半透明二维码、EULA/NOTICE/免责声明摘要和“请暂停阅读以上声明”，并叠加左右上角常驻水印。服务端通过 `load` 消息发送当前歌名、播放列表标题、法律摘要、二维码地址、水印文本和片头时长；片头显示期间视频暂停，结束后开始播放 MV，播放时间轴包含这段片头。片头不再由 ffmpeg 生成，也不占用成片缓存。
- 打开搜索详情时按需获取所选分P的原始 MV（`data/media/mv/<bvid>-p<N>.mp4`）作为手机端上方预览（不经过任何成片合成、无片头/歌词/二维码）：B 站歌曲（bvid）走免登录 720P 解析下载并 ffmpeg 混流音视频。
- B 站歌曲在详情打开/加入队列/起播时异步获取歌词（多来源聚合），播放列表预处理会等歌词获取完成后再合成；若最终无歌词（未匹配/失败/纯音乐），使用内部哨兵 `__none__` 合成：MV 正常烧录二维码，但不烧录歌词。
- **多查询聚合**：每个歌词来源（网易云、LRCLIB、酷狗 KRC）每次都会同时搜索四类关键词：原始标题、标题提取词、用户搜索词、当前分P名；四类搜索结果合并去重后统一排序、生成候选和自动最优（缓存版本 v7）。
- **网易云歌词**（[lyrics_netease.go](/home/wayne/date/OPENwebKTV/lyrics_netease.go)）：从 B 站标题提取歌名/歌手（`《歌名》- 歌手` 等；无书名号时用标题包含匹配 + 时长匹配），过滤翻唱/伴奏/Live/Remix/粤语版等版本与作词作曲/版权等制作信息行，支持 YRC 逐字 + LRC 逐行两种来源同时入候选；**同一来源匹配到的多首候选歌曲都分别保留为独立卡片**（来源名带歌名/艺人，`Priority` 按匹配度排序）。API 为 `music.163.com/api/cloudsearch/pc`（回退 `api/search/get/web`）与 `api/song/lyric/v1`（回退 `api/song/lyric`），仅需 Referer 无需登录。
- **无匹配时的兜底搜索**：先按正常标题/歌手搜索；仍无结果时提取标题中被 `《》`、`〈〉`、`<>`、`「」`、`『』`、`“”`、`‘’`、`""`、`''` 包裹的名称**逐个搜索**（此阶段放宽艺人/时长/版本限制，允许出现翻唱/多版本候选并分别成卡片）；若还没有，则使用用户当时的搜索词（`Song.SearchQuery`，随歌曲持久化）搜索。
- **其他歌词源**：`LRCLIB`（`lrclib.net/api/search`，行级同步歌词，免费无 Key，按歌词文本去重后多候选成卡片）；`AMLL TTML DB`（镜像 `amll-ttml-db.stevexmh.net/ncm/<neteaseId>`，当网易云候选只有 LRC 逐行时补充逐字 TTML 卡片，4 秒超时不影响主流程）。**酷狗 KRC**（[lyrics_kugou.go](/home/wayne/date/OPENwebKTV/lyrics_kugou.go)）：`mobilecdn.kugou.com` 搜索歌曲 hash → `lyrics.kugou.com/search` + `/download` 获取 KRC，XOR+zlib 解密后按逐字时间轴解析，最多返回 3 个候选歌曲的卡片。QQ 音乐 QRC 仍待接入（需要专用 3DES 解密）。
- **歌词缓存（按 BV + 分P，当前 v7）**：`data/lyrics/<bvid>-p<N>.json` 保存该 B 站视频当前分P的清理后元信息、所有候选 `LyricTrack`（含来源、优先级、逐字/逐行）、各来源状态与过期时间（命中 7 天、未命中 12 小时、全部失败 10 分钟；版本升级自动失效），同一 BV+分P 并发请求合并；重启后直接复用缓存。**刷新按钮会先删除当前分P对应的本地歌词缓存文件、立即清空该歌曲的歌词来源卡片列表（界面显示“歌词获取中…”）并重置自动最优，然后重新抓取、重建候选与重合成当前成片**。
- 歌词时间轴只相对 MV 片段（`offsetMs`）；片头由 MV 页面单独展示，不影响歌词时间轴。ASS 使用 `\kf` 逐词卡拉 OK 高亮，歌词字号约 100px@720p（较之前的 130px 适当缩小），焦点与下一句**同字号**。
- **歌词版式**：**成片 MV** 采用两行左右排列（左上 + 右下）且**焦点行交替**：偶数句焦点在左上、下一句在右下；奇数句焦点在右下、下一句在左上。焦点行逐词高亮，下一句为同字号灰色预览；**一句唱完到下一句开始之间（以及最后一句结束后）不会整体消失**：焦点行取消高亮并保持灰色显示，下一句预览继续保留，直到下一句开始时更新。逐字歌词超长句按词边界自动用 `\N` 换行；逐行歌词不自动拆行，必要时缩小字号。**控制端歌词预览不使用这种排版**，只按正常顺序左对齐显示当前句与下一句，且避免重复重绘造成闪烁。
- 视频成片时长等于 MV 合成层；播放总时长 = HTML 片头 + 视频，播放位置与 seek 使用包含 HTML 片头的总时间轴。
- 二维码内容为 `OWK_PUBLIC_URL + "/mobile/"`，在启动时生成；HTML 片头和 MV 画面均展示该二维码（半透明）。修改 `OWK_PUBLIC_URL` 后需要重新合成 MV 画面，HTML 片头的二维码直接读取 `/qr/mobile.png`。

## 目录结构

```
main.go        启动入口
config.go      配置与环境变量
bilibili.go    B 站免登录搜索 + 720P 取流（view/playurl/WBI，参考 vidlink）
lyrics_netease.go 网易云歌词来源（搜索匹配 + 兜底搜索 + 多候选 + YRC/LRC 解析）
lyrics_lrclib.go  LRCLIB 歌词来源（行级）
lyrics_kugou.go   酷狗 KRC 歌词来源（XOR+zlib 解密，逐字）
lyrics_amll.go    AMLL TTML DB 逐字补充与 TTML 解析
lyrics_cache.go   按 B 站 BV 号的歌词磁盘缓存与来源聚合
ffmpeg_progress.go ffmpeg -progress 解析与下载/合成进度辅助
model.go       Word / LyricLine / LyricTrack / Song、歌词排序/对齐
segment.go     自动分词（词典 + DP）
catalog.go     歌曲目录、动态注册
sources.go     MVSource / LyricSource 接口与注册工厂（接入真实源）
ass.go         ASS 字幕生成（左右两行、交替焦点、逐词 karaoke）
media.go       ffmpeg 成片合成、原始 MV 缓存、二维码与任务队列
intro_outro.go 旧版 ffmpeg 片头卡片生成代码（当前不再调用，片头已改由 MV 端 HTML/CSS 绘制）
Makefile       默认 CGO_ENABLED=0 的静态构建目标
core.go        全局状态机、控制端状态、播放控制、持久化、广播
ws.go          WebSocket 客户端与管理
server.go      HTTP 路由与嵌入前端
web/           mv、mobile、legal 页面 + noll-ui 样式
data/          运行时生成（被 .gitignore 忽略）
```

## 数据与持久化

- `data/state.json`：控制端 Cookie->编号与同意状态、每首歌的歌词选择/手动偏移、**合成过成片的点过历史**（上次播放列表不恢复）（置顶用，启动时会按本地成片缓存校验）、引用的真实歌曲元信息（B 站 bvid 的标题/UP 主/时长/**搜索词**/**分P列表与当前选中分P**等，重启后播放列表仍可解析）。
- `data/lyrics/<bvid>-p<N>.json`：按 BV 号 + 分P缓存的歌词候选与来源状态（网易云等）。
- `data/media/mv/<bvid>-p<N>.mp4`：所选分P原始 MV 缓存；`comp/<id>.mp4 + <id>.json`：MV+歌词+二维码合成层缓存；`final/<id>.mp4 + <id>.json`：MV 成片及 sidecar（歌词来源 ID、合成 key（含分P）、时长），重启后已合成且当前分P/歌词来源仍匹配的成片直接复用；旧版 `intro/` 目录不再生成新文件。
- 歌曲从播放列表移除时，如果它正在合成，会立即取消对应 ffmpeg 进程并清理该歌曲的 `final/comp` 文件与临时工作目录（旧版 `intro` 文件若存在也会一并清理）；原始 MV 缓存保留。
- 视频编码默认优先探测硬件编码器（NVENC/QSV/AMF/VAAPI），探测失败回退 `libx264 superfast + CRF 28`；使用 VAAPI 时合成阶段同时启用 VAAPI 硬件解码与硬件编码；中间文件不加 `+faststart`，只在最终成片写入。
- 每次启动都会清空播放列表（保留歌曲目录、历史、歌词选择/偏移、控制端编号/Cookie 与同意状态等持久状态），播放器回到 idle。
- 服务端无鉴权（局域网信任模型）；如需公网暴露请自行加反向代理与访问控制。

## 许可证与合规

- 源代码许可证：[GNU AGPL-3.0](LICENSE)；完整免责声明见 [DISCLAIMER.md](DISCLAIMER.md)，使用条款见 [EULA.md](EULA.md)，第三方声明见 [NOTICE](NOTICE)。
- 页面内法律入口：`/legal`；MV 空闲页展示源码地址与运行时内容版权声明。
- 本项目不提供、也不会提供公网 demo、在线演示或官方托管服务；GitHub Releases 仅分发程序编译产物，不包含第三方视频、音频或歌词内容。用户自行构建时，源代码许可按 AGPL-3.0 执行。
- 通过 AGPL-3.0 网络交互提供源码的合规入口：https://github.com/wzmwayne/OPENwebKTV

## 说明

- 前端风格使用 [noll-ui](https://wzml.us.ci/noll-ui/)（类前缀 `mdst-`），已拷贝其 `dist/noll-ui.min.css` 与许可证到 `web/`；页面仅使用少量自己的布局 CSS。
- 依赖：`github.com/gorilla/websocket`、`github.com/skip2/go-qrcode`。本机环境通过 `127.0.0.1:6767` 代理 + `GOPROXY=https://goproxy.cn` 拉取（CERNET/教育镜像未提供可用 Go proxy）。
- 后续接入真实数据的建议接入点：实现 `MVSource` / `LyricSource`（见 `sources.go`），在 `NewMVSource` / `NewLyricSource` 中按 `OWK_MV_SOURCE` / `OWK_LYRIC_SOURCE` 注册；新增歌词提供者实现 `lyricProvider` 后加入 `newCachedNeteaseLyricSource` 的 providers 即可复用 BV 缓存、多来源聚合、刷新与重合成。

### 接入 MV 源 / 歌词源

```go
type MVSource interface {
    Name() string
    FetchMV(ctx context.Context, song *Song, outPath string, progress func(MVProgress)) error
}
type LyricSource interface {
    Name() string
    FetchLyrics(ctx context.Context, song *Song) ([]LyricTrack, error)
}
```

- `MVSource.FetchMV`：把歌曲原始 MV（不含歌词/二维码）写入 `outPath` 并可汇报下载/生成进度，媒体模块负责缓存与后续合成。当前实现为 B 站（`bilibili.go`）。
- `LyricSource.FetchLyrics`：返回该歌曲的全部候选歌词来源（含逐行/逐字时间轴、偏移）；缺失逐字时由 `SegmentText` 自动分词并分配时长，排序/自动选择/全局选择逻辑不变。
- 注册位置：`NewMVSource(cfg)` / `NewSearchSource(cfg, cat)` / `NewLyricSource(cfg)`（`sources.go`）；环境变量 `OWK_MV_SOURCE`、`OWK_SEARCH_SOURCE`、`OWK_LYRIC_SOURCE` 选择具体源。
- **已接入的 B 站实现**（`bilibili.go`，参考 `~/date/vidlink/internal/extract/bilibili`）：
  - 搜索：`x/web-interface/search/type`（非签名，风控/失败自动回退 `x/web-interface/wbi/search/type` + WBI 签名）；
  - 分P：`x/web-interface/view` 返回 `pages[]`（每个分P的 `page/cid/part/duration`）；搜索结果的时长是多P合计时长，打开详情后调用 `FetchMVInfo` 获取分P列表并默认选 P1，用户可在详情页切换；
  - MV：按当前选中的分P cid → `x/player/playurl?qn=64&fnval=4048&try_look=1`（非签名，失败回退 WBI）；从 DASH 中只选 `高度 ≤720P` 的视频流（同高度 H.264 优先、再按码率），选最佳音频，下载后 ffmpeg `-c copy` 混流为 MP4；未配置任何 Cookie；
  - WBI 密钥来自 `x/web-interface/nav`（匿名也可获取 `wbi_img`），带 6 小时内存缓存；
- **已接入的额外歌词源**：
  - LRCLIB（开放 API，行级 `syncedLyrics`，免费无 Key）；
  - AMLL TTML DB（按网易云 ID 取逐字 TTML，当前使用社区镜像，网易云无逐字时补充）；
  - 酷狗 KRC（匿名接口搜索 + KRC 解密，逐字）。
- **尚待接入的逐字源**：
  - QQ 音乐 QRC（匿名可用，需专用 3DES 解密，逐字）；
  - Apple Music 逐字（私有接口，需开发者+用户令牌，不建议接入）；汽水音乐（无稳定公开接口）；
  - 可参考的开源聚合实现：`stephen-zeng/LrcAPI-Go`、`0x535a/LrcAPI`、`WXRIW/Lyricify-Lyrics-Helper`、LDDC。
  - Fuyu（`~/date/Fuyu`）的歌词核心在 `src/desktop/tauri/crates/fuyu-kernel/src/lyrics` 与 `src/fuyu/plugins/lyrics`，仅作参考未复制代码（其许可证为 AGPL-3.0）。
