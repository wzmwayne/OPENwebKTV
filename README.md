# OPENwebKTV · OwK（Go 重构版）

基于 Go 的局域网 KTV 系统重构骨架：服务端统一编排播放状态，并提前把 **片头 + MV + 逐字歌词 + 二维码 + 片尾** 合成成一个完整 MP4，MV 端只负责播放这个视频。

> 当前为框架阶段：搜索、MV、歌词都使用内置**演示数据**与 ffmpeg 占位资源；真实 B 站抓取逻辑后续接入。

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

没有构建步骤，两个前端页面、noll-ui 样式和片头片尾视频都通过 `go:embed` 嵌入二进制。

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

### 重新生成内置片头片尾

片头片尾是内置（embedded）视频，同时提供代码用 ffmpeg 重新生成的入口，确保可复现/开源：

```bash
go run . -regen-assets   # 用 ffmpeg 重写 assets/intro.mp4 与 assets/outro.mp4
go build -o owk .        # 重新构建以嵌入新资源
```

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
  - **搜索**：搜索栏；空查询返回全部演示歌曲。**“点过”的歌曲会在匹配结果中置顶**（最近点过在前），点击置顶卡片直接加入播放队列，点“详情”进入歌曲页。
  - **歌曲详情**：上方是 MV 预览（原始 MV，本地播放），下方是各歌词来源解析后的动态滚动歌词，逐字高亮跟随上方预览视频时间轴；可逐个来源“预览”，也可“使用此歌词”（全局生效）或“自动选择最优”。
  - **播放列表**：展示队列、当前播放项、每首歌的预处理状态（排队中/处理中阶段/已合成/失败），可播放/移除/清空。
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

- 播放列表变化时，自动预处理**前 3 首**（`ensureTopLocked`）：生成演示 MV -> 生成 ASS 歌词字幕 -> 合成（缩放居中 720p + 歌词烧录 + 右上角二维码）-> 拼接片头/片尾 -> 产出 `data/media/final/<songId>.mp4`。并发上限 2，阶段状态实时推送到控制端。
- 打开搜索详情时按需生成原始 MV（`data/media/mv/<songId>.mp4`）作为手机端上方预览。
- 歌词时间轴只相对 MV 片段（`offsetMs`），不加片头时长：片头是在 MV 之前通过 concat 拼接的，因此成片里歌词自动随 MV 延后。ASS 使用 `\kf` 逐词卡拉 OK 高亮。
- **歌词版式**：成片内采用常见的左右两行排列——当前句在画面左上方（逐词卡拉 OK 高亮），下一句在右下方（灰色小字预览）；控制端详情里的歌词预览也同步为“当前句居左 + 下一句居右”的两行排列，显示分词后的逐词高亮与预备唱提示。
- 成片时长约 `片头 + MV + 片尾`；播放位置、seek 均为成片时间轴。
- 二维码内容为 `OWK_PUBLIC_URL + "/mobile/"`，在启动时生成并烧录进每个成片，修改 `OWK_PUBLIC_URL` 后需要重新合成（删除 `data/media/final` 或重启服务/触发重合成）。

## 目录结构

```
main.go        启动入口、-regen-assets
config.go      配置与环境变量
model.go       Word / LyricLine / LyricTrack / Song、歌词排序与对齐
catalog.go     演示歌曲、歌词源、搜索
ass.go         ASS 字幕生成（逐字 karaoke）
media.go       ffmpeg：演示 MV、成片合成、片头片尾生成、二维码
core.go        全局状态机、控制端状态、播放控制、持久化、广播
ws.go          WebSocket 客户端与管理
server.go      HTTP 路由与嵌入前端
web/           mv、mobile 页面 + noll-ui 样式
assets/        内置 intro.mp4 / outro.mp4（可用 -regen-assets 重生成）
data/          运行时生成（被 .gitignore 忽略）
```

## 数据与持久化

- `data/state.json`：控制端 Cookie->编号、播放列表、每首歌的歌词选择、点过历史（置顶用）。
- `data/media/mv/<id>.mp4`：原始演示 MV 缓存；`final/<id>.mp4 + <id>.json`：成片及 sidecar（歌词来源 ID、时长），重启后已合成且歌词来源仍匹配的成片直接复用。
- 重启后播放器回到 idle（播放列表和状态保留），控制端编号/Cookie 不变。
- 服务端无鉴权（局域网信任模型）；如需公网暴露请自行加反向代理与访问控制。

## 说明

- 前端风格使用 [noll-ui](https://wzml.us.ci/noll-ui/)（类前缀 `mdst-`），已拷贝其 `dist/noll-ui.min.css` 与许可证到 `web/`；页面仅使用少量自己的布局 CSS。
- 依赖：`github.com/gorilla/websocket`、`github.com/skip2/go-qrcode`。本机环境通过 `127.0.0.1:6767` 代理 + `GOPROXY=https://goproxy.cn` 拉取（CERNET/教育镜像未提供可用 Go proxy）。
- 后续接入真实数据时的建议接入点：`catalog.go` 替换为真实搜索/歌词来源，`media.go` 替换演示 MV 生成与下载逻辑；状态机、合成管线、协议与控制端渲染可复用。
