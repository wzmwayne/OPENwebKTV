package main

import "fmt"

const watermarkTopText = "内容版权归原作者所有 · 禁止二次使用"
const watermarkBottomText = "github:wzmwayne/OPENwebKTV"

var introLegalLines = []string{
	"本视频由 wzmwayne/OPENwebKTV 开源免费程序合成",
	"禁止倒卖 · 禁止商业分发 · 禁止二次使用",
	"视频、音频、歌词等内容取自 bilibili 等第三方平台，版权归原作者所有",
	"本项目与 bilibili 等平台无官方关联；不提供公网 demo 或官方托管服务",
	"完整 EULA / NOTICE / 免责声明：/legal",
}

const introPauseText = "请暂停阅读以上声明"

func drawtextFont(cfg Config) string {
	if cfg.FontFile != "" {
		return "fontfile='" + cfg.FontFile + "'"
	}
	return "font='" + cfg.AssFont + "'"
}

// watermarkDrawtexts 返回左上版权声明与左下源码地址的 drawtext 滤镜片段（带前导逗号）。
func watermarkDrawtexts(cfg Config, pad int, topFile, bottomFile string) string {
	topSize := cfg.Height / 38
	if topSize < 14 {
		topSize = 14
	}
	bottomSize := cfg.Height / 34
	if bottomSize < 14 {
		bottomSize = 14
	}
	font := drawtextFont(cfg)
	return fmt.Sprintf(",drawtext=%s:textfile=%s:fontcolor=white@0.82:fontsize=%d:x=%d:y=%d:borderw=2:bordercolor=black@0.65,drawtext=%s:textfile=%s:fontcolor=white@0.82:fontsize=%d:x=%d:y=h-th-%d:borderw=2:bordercolor=black@0.65", font, topFile, topSize, pad, pad, font, bottomFile, bottomSize, pad, pad)
}
