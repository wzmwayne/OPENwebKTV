# OPENwebKTV · OwK（Go 重构版）

基于 Go 的局域网 KTV 系统重构骨架：服务端统一编排播放状态，并提前把 **片头 + MV + 逐字歌词 + 二维码 + 片尾** 合成成一个完整 MP4，MV 端只负责播放这个视频。

> 当前阶段：搜索与 MV 已接入 B 站免登录接口（参考 vidlink：非签名搜索/取流，失败回退 WBI 签名；MV 限 720P 及以下、H.264 优先）；歌词以**网易云音乐**为主力（YRC 逐字优先，LRC 逐行兜底），按 B 站 BV 号落盘缓存（`data/lyrics/<bvid>.json`）。

## 运行

依赖：

- Go 1.24+
- ffmpeg / ffprobe 7.x（含 libx264、aac、libass）
- 中文字体（默认查找 Noto Sans CJK，可用 `OWK_FONT_FILE` 指定）

```bash
go run .
# 或
go build -o owk . && ./owk
```

默认启动在 `:6780`：

- MV 端：`http://<lan-ip>:6780/mv/`
- 控制端：`http://<lan-ip>:6780/mobile/`（视频右上角二维码也指向这里）
- 健康检查：`/healthz`

没有构建步骤，两个前端页面与 noll-ui 样式通过 `go:embed` 嵌入二进制；片头片尾由 ffmpeg 按歌曲与播放列表动态生成。

### 环境变量

| 变量 | 默认 | 说明 |
|---|---|---|
| `OWK_ADDR` | `:6780` | 监听地址 |
| `OWK_PUBLIC_URL` | `http://<局域网IP>:<端口>` | 二维码里编码的对外地址；手机扫码访问用 |
| `OWK_DATA` | `data` | 状态与媒体目录 |
| `OWK_FFMPEG` / `OWK_FFPROBE` | `ffmpeg` / `ffprobe` | 可执行文件路径 |
| `OWK_FONT_FILE` | 自动探测 Noto CJK | ffmpeg drawtext 字体文件 |
| `OWK_ASS_FONT` | `Noto Sans CJK SC` | 歌词 ASS 字体名 |
| `OWK_WIDTH` / `OWK_HEIGHT` / `OWK_FPS` | `1280` / `720` / `30` | 成片规格（其他尺寸的 MV 会等比缩放并居中补黑边到 720p） |
| `OWK_INTRO_SEC` / `OWK_OUTRO_SEC` | `2` / `2` | 片头片尾时长（秒） |
| `OWK_LEADIN_SEC` | `5` | 每首歌开头“预备唱”提示时长（秒，带逐点高亮点） |
| `OWK_MV_SOURCE` | `bilibili` | MV 源：`bilibili` = B 站免登录 720P 解析（DASH 选择 ≤720P、H.264 优先，非签名接口失败回退 WBI）；`demo` = ffmpeg 占位视频 |
| `OWK_SEARCH_SOURCE` | 随 MV 源 | 搜索源：`bilibili`（B 站搜索接口，非签名失败回退 WBI）或 `demo`；未设置时 MV 源为 demo 则 demo，否则 bilibili |
| `OWK_LYRIC_SOURCE` | `netease` | 歌词源：`netease`（默认，演示曲库仍用 demo 词；真实 B 站歌曲按 BV 缓存后查网易云 YRC/LRC）、`demo`、`none` |

## 架构

```
浏览器 MV 端  <--WS /ws/mv-------->  Go 服务端（唯一状态机）
浏览器 控制端 × N <--WS /ws/mobile-->  │
                                    ├─ Core：播放列表/当前播放/PlayerView/每个控制端的 CtlState
                                    ├─ Media：ffmpeg 预处理与合成队列（并发 2）
                                    ├─ catalog：演示歌曲/歌词源/排序
                                    └─ data/state.json（持久化） + data/media/（成品视频）
```

### MV 端（`/mv/`）

只做四件事：

1. 通过 `/ws/mv` 接收服务端指令（`load` / `play` / `pause` / `seek` / `unload`）并操作一个全屏 `<video>`。
2. 播放的永远是服务端合成的**单个成片 MP4**（`/media/final/<songId>.mp4`），页面不叠加任何歌词/二维码/片头片尾。
3. 每 ~250ms 向服务端上报时间、播放/暂停、是否被自动播放策略拦截；播完上报 `ended`。
4. 浏览器阻止自动播放时提示：**按 回车 / OK / 任意方向键 / 点击屏幕** 开始播放，然后继续 `video.play()`。

### 控制端（`/mobile/`）

- 首次访问 `/mobile/` 时服务端下发 `owk_cid` Cookie 并分配递增编号（控制端 #1、#2 …）；Cookie->编号映射持久化在 `data/state.json`，重启后仍是同一个控制端。
- 每个控制端通过独立 WebSocket 长连接（`/ws/mobile`）接收服务端下发的完整状态；**页面本身不维护应用状态机**：Tab、搜索词、结果、打开的歌曲、歌词预览选择、播放控制全部是发事件给服务端，由服务端更新状态再推送回来。
- 三个 Tab：
  - **搜索**：搜索栏实时搜索（默认走 B 站搜索，服务端异步请求，搜索中会显示状态）；空查询显示点过的歌曲/历史。**“点过”的歌曲会在匹配结果中置顶**（最近点过在前），点击置顶卡片直接加入播放队列，点“详情”进入歌曲页。真实 B 站结果只有元信息（标题/UP 主/时长），点开详情后由服务端下载 720P 原始 MV。
  - **歌曲详情**：上方是 MV 预览（原始 MV，本地播放）；下方每个歌词来源都有独立卡片，卡片内直接显示该来源解析后的动态滚动歌词（当前句居左 + 下一句居右、逐词高亮跟随上方 MV 时间轴），所有来源同时显示便于直接对比；每张卡片可“使用此歌词”（全局生效），也可“自动选择最优”。
  - **播放列表**：展示队列、当前播放项、每首歌的预处理状态（排队中/处理中阶段/已合成/失败），可播放/移除/清空。**当前歌曲在播放结束或被切歌（下一首/上一首/点击其他歌）时会自动从播放列表移除**（重播当前歌不移除）。
  - **控制**：当前歌曲、进度条（可拖动 seek，时间轴是包含片头片尾的成片时间轴）、上一首/播放暂停/下一首；MV 未连接或等待按键时会有提示。

### 歌词来源与自动选择

每个歌词来源包含来源名、行级/逐字时间轴、整体偏移 `offsetMs`。排序规则：

1. 有按字时间轴（word）优先于逐行（line）；
2. 再按与 MV 的**时间差**（歌词结束时间与 MV 时长之差）从小到大；
3. 再按偏移绝对值；
4. 再按 ID 稳定排序。

默认使用自动最优；控制端选择某个来源后按歌曲全局保存，所有控制端/成片共享，并立刻使该歌曲的成片失效并重新合成（若正在播放这首歌，新成片就绪后会按当前位置热加载）。

演示曲库里每首歌有三个来源：A 逐字对齐（最优）、C 逐字带偏移（时差 3s）、B 逐行对齐。
- **自动分词**：没有逐字时间轴的歌词行会经过 `SegmentText` 自动分词（内置常用词词典 + 最少词数动态规划，最长词优先；未命中的字自动退化为单字），再按字数比例分配逐词时长。演示歌词的逐词来源即由该分词生成，例如“星光 / 洒落 / 在 / 这片 / 海面”。
- **预备唱**：每首歌的成片与预览在最开头插入可配置时长（默认 5 秒）的“预备唱 · · · · ·”提示行，5 个点按时间逐点高亮；演示歌词的正常句子从 5 秒后开始。

### 预处理与合成

- 播放列表变化时，自动预处理**前 3 首**（`ensureTopLocked`）：生成原始 MV -> 生成 ASS 歌词字幕 -> 合成（缩放居中 720p + 放大歌词烧录 + 半透明二维码）-> 动态生成片头/片尾 -> 拼接 -> 产出 `data/media/final/<songId>.mp4`。并发上限 2，阶段状态实时推送到控制端。
- **动态片头/片尾**：各 2 秒（`OWK_INTRO_SEC` / `OWK_OUTRO_SEC`，默认 2），都由 ffmpeg 按当前歌曲与播放列表上下文生成：片头显示“当前播放”歌名 + 播放列表前 5 首；片尾显示“即将播放 <下一首>”或“无下一首”+ 播放列表前 5 首；两者右上角都带半透明二维码（透明度 0.6）。播放列表上下文（从前歌曲开始的前 5 首 + 下一首）会进入成片缓存键，变化时自动重合成；正常顺序播放时前一首先移除不会使下一首已预合成的上下文失效。
- 打开搜索详情时按需获取原始 MV（`data/media/mv/<songId>.mp4`）作为手机端上方预览（不经过任何成片合成、无片头片尾/歌词/二维码）：demo 歌曲用 ffmpeg 占位生成，B 站歌曲（bvid）走免登录 720P 解析下载并 ffmpeg 混流音视频。
- 真实 B 站歌曲在详情打开/加入队列/起播时异步获取歌词（网易云为主力），播放列表预处理会等歌词获取完成后再合成；若最终无歌词（未匹配/失败/纯音乐），使用内部哨兵 `__none__` 合成：MV 正常烧录二维码/片头片尾，但不烧录歌词、不显示预备唱。
- **网易云歌词**（[lyrics_netease.go](/home/wayne/date/OPENwebKTV/lyrics_netease.go)）：从 B 站标题提取歌名/歌手（`《歌名》- 歌手` 等；无书名号时用标题包含匹配 + 时长匹配），过滤翻唱/伴奏/Live/Remix 等版本与作词作曲等制作信息行，支持 YRC 逐字 + LRC 逐行两种来源同时入候选（逐字优先）；API 为 `music.163.com/api/cloudsearch/pc`（回退 `api/search/get/web`）与 `api/song/lyric/v1`（回退 `api/song/lyric`），仅需 Referer 无需登录。
- **歌词缓存（按 BV 号）**：`data/lyrics/<bvid>.json` 保存该 B 站视频的清理后元信息、所有候选 `LyricTrack`、各来源状态与过期时间（命中 7 天、未命中 12 小时、全部失败 10 分钟；版本升级自动失效），同一 BV 并发请求合并；重启/重下同一 BV 视频直接复用缓存。
- 歌词时间轴只相对 MV 片段（`offsetMs`），不加片头时长：片头是在 MV 之前通过 concat 拼接的，因此成片里歌词自动随 MV 延后。ASS 使用 `\kf` 逐词卡拉 OK 高亮，歌词字号已放大（当前句约 65px@720p）。
- **歌词版式**：成片内采用常见的左右两行排列——当前句在画面左上方（放大的逐词卡拉 OK 高亮），下一句在右下方（灰色预览）；控制端详情中每个歌词来源卡片内也用同样的左右两行排列同步预览。
- 成片时长约 `片头 + MV + 片尾`；播放位置、seek 均为成片时间轴。
- 二维码内容为 `OWK_PUBLIC_URL + "/mobile/"`，在启动时生成并烧录进片头、片尾与 MV 画面，均带 0.6 透明度；修改 `OWK_PUBLIC_URL` 后需要重新合成（删除 `data/media/final` 或重启服务/触发重合成）。

## 目录结构

```
main.go        启动入口
config.go      配置与环境变量
bilibili.go    B 站免登录搜索 + 720P 取流（view/playurl/WBI，参考 vidlink）
lyrics_netease.go 网易云歌词来源（搜索匹配 + YRC/LRC 解析）
lyrics_cache.go   按 B 站 BV 号的歌词磁盘缓存与来源聚合
model.go       Word / LyricLine / LyricTrack / Song、歌词排序/对齐/预备唱
segment.go     自动分词（词典 + DP）
catalog.go     歌曲目录、搜索、演示歌词生成
sources.go     MVSource / LyricSource 接口与注册工厂（接入真实源）
demo_mv.go     演示 MV 源（ffmpeg 占位视频）
demo_lyrics.go 演示歌词源
ass.go         ASS 字幕生成（左右两行、逐词 karaoke、预备唱）
media.go       ffmpeg 成片合成、原始 MV 缓存、二维码与任务队列
intro_outro.go 动态片头/片尾卡片生成（歌曲名/队列前5首/二维码）
core.go        全局状态机、控制端状态、播放控制、持久化、广播
ws.go          WebSocket 客户端与管理
server.go      HTTP 路由与嵌入前端
web/           mv、mobile 页面 + noll-ui 样式
data/          运行时生成（被 .gitignore 忽略）
```

## 数据与持久化

- `data/state.json`：控制端 Cookie->编号、播放列表、每首歌的歌词选择、点过历史（置顶用）、引用的真实歌曲元信息（B 站 bvid 的标题/UP 主/时长等，重启后播放列表仍可解析）。
- `data/lyrics/<bvid>.json`：按 BV 号缓存的歌词候选与来源状态（网易云等）。
- `data/media/mv/<id>.mp4`：原始演示 MV 缓存；`final/<id>.mp4 + <id>.json`：成片及 sidecar（歌词来源 ID、合成上下文 key、时长），重启后已合成且歌词来源仍匹配的成片直接复用。
- 重启后播放器回到 idle（播放列表和状态保留），控制端编号/Cookie 不变。
- 服务端无鉴权（局域网信任模型）；如需公网暴露请自行加反向代理与访问控制。

## 说明

- 前端风格使用 [noll-ui](https://wzml.us.ci/noll-ui/)（类前缀 `mdst-`），已拷贝其 `dist/noll-ui.min.css` 与许可证到 `web/`；页面仅使用少量自己的布局 CSS。
- 依赖：`github.com/gorilla/websocket`、`github.com/skip2/go-qrcode`。本机环境通过 `127.0.0.1:6767` 代理 + `GOPROXY=https://goproxy.cn` 拉取（CERNET/教育镜像未提供可用 Go proxy）。
- 后续接入真实数据的建议接入点：实现 `MVSource` / `LyricSource`（见 `sources.go`），在 `NewMVSource` / `NewLyricSource` 中按 `OWK_MV_SOURCE` / `OWK_LYRIC_SOURCE` 注册，再把真实搜索接到 `catalog.go`；状态机、合成管线、协议与控制端渲染可复用。

### 接入 MV 源 / 歌词源

```go
type MVSource interface {
    Name() string
    FetchMV(ctx context.Context, song *Song, outPath string) error
}
type LyricSource interface {
    Name() string
    FetchLyrics(ctx context.Context, song *Song) ([]LyricTrack, error)
}
```

- `MVSource.FetchMV`：把歌曲原始 MV（不含歌词/二维码/片头片尾）写入 `outPath`，媒体模块负责缓存与后续合成。当前 `demo` 用 ffmpeg 生成彩屏+音调占位 MV。
- `LyricSource.FetchLyrics`：返回该歌曲的全部候选歌词来源（含逐行/逐字时间轴、偏移）；缺失逐字时由 `SegmentText` 自动分词并分配时长，排序/自动选择/全局选择逻辑不变。
- 注册位置：`NewMVSource(cfg)` / `NewSearchSource(cfg, cat)` / `NewLyricSource(cfg)`（`sources.go`）；环境变量 `OWK_MV_SOURCE`、`OWK_SEARCH_SOURCE`、`OWK_LYRIC_SOURCE` 选择具体源。
- **已接入的 B 站实现**（`bilibili.go`，参考 `~/date/vidlink/internal/extract/bilibili`）：
  - 搜索：`x/web-interface/search/type`（非签名，风控/失败自动回退 `x/web-interface/wbi/search/type` + WBI 签名）；
  - MV：`x/web-interface/view` 取 cid → `x/player/playurl?qn=64&fnval=4048&try_look=1`（非签名，失败回退 WBI）；从 DASH 中只选 `高度 ≤720P` 的视频流（同高度 H.264 优先、再按码率），选最佳音频，下载后 ffmpeg `-c copy` 混流为 MP4；未配置任何 Cookie；
  - WBI 密钥来自 `x/web-interface/nav`（匿名也可获取 `wbi_img`），带 6 小时内存缓存；
  - 搜索/原始 MV 结果按歌曲 `Source` 字段路由，旧 demo 歌曲与 B 站歌曲可在同一列表共存。
- **其他可用逐字/逐行源（调研，尚未接入）**：
  - QQ 音乐 QRC（匿名可用，需专用 3DES 解密，逐字）；
  - 酷狗 KRC（匿名接口 `lyrics.kugou.com/search` + `/download`，XOR+zlib 解密，逐字）；
  - AMLL TTML DB（GitHub `amll-dev/amll-ttml-db`，按网易云/QQ 等平台 ID 取 TTML，逐字，有社区镜像）；
  - LRCLIB（开放 API，行级 `syncedLyrics`；新 v1 记录带 `lyricsfile` YAML 与 `hasWordSync` 时含逐字）；
  - Apple Music 逐字（私有接口，需开发者+用户令牌，不建议接入）；汽水音乐（无稳定公开接口）；
  - 可参考的开源聚合实现：`stephen-zeng/LrcAPI-Go`、`0x535a/LrcAPI`、`WXRIW/Lyricify-Lyrics-Helper`、LDDC。
  - Fuyu（`~/date/Fuyu`）的歌词核心在 `src/desktop/tauri/crates/fuyu-kernel/src/lyrics` 与 `src/fuyu/plugins/lyrics`，仅作参考未复制代码（其许可证为 AGPL-3.0）。
