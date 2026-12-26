package main

import (
	"fmt"
	"strings"
)

// buildASS 生成烧录进 MV 片段的 ASS 字幕。
// 版式：常见的左右两行排列 —— 当前句在左上（逐词 karaoke 高亮），下一句在右下（灰色预览）。
// leadInMs > 0 时，开头插入“预备唱”提示（带 5 个逐点高亮的点）。
// shiftMs 为额外时间平移（通常为 0）；OffsetMs 已在 presentLines 中应用。
func buildASS(track *LyricTrack, shiftMs, totalDurMs int64, width, height int, fontName string, leadInMs int64) string {
	if fontName == "" {
		fontName = "Noto Sans CJK SC"
	}
	activeSize := height / 11
	if activeSize < 24 {
		activeSize = 24
	}
	nextSize := height / 16
	if nextSize < 18 {
		nextSize = 18
	}
	var b strings.Builder
	b.WriteString("[Script Info]\n")
	b.WriteString("ScriptType: v4.00+\n")
	b.WriteString(fmt.Sprintf("PlayResX: %d\nPlayResY: %d\n", width, height))
	b.WriteString("WrapStyle: 2\n")
	b.WriteString("ScaledBorderAndShadow: yes\n")
	b.WriteString("YCbCr Matrix: TV.601\n\n")
	b.WriteString("[V4+ Styles]\n")
	b.WriteString("Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding\n")
	b.WriteString(fmt.Sprintf("Style: Lyric,%s,%d,&H0076F1FF,&H80FFFFFF,&H00000000,&H80000000,1,0,0,0,100,100,0,0,1,3,1,1,0,0,0,1\n",
		fontName, activeSize))
	b.WriteString(fmt.Sprintf("Style: Next,%s,%d,&H00B8B8B8,&H00B8B8B8,&H00000000,&H80000000,0,0,0,0,100,100,0,0,1,2,1,3,0,0,0,1\n\n",
		fontName, nextSize))
	b.WriteString("[Events]\n")
	b.WriteString("Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n")
	if track == nil {
		return b.String()
	}
	lines := presentLines(track, leadInMs)
	leftX := width * 5 / 100
	rightX := width - leftX
	activeY := height * 72 / 100
	nextY := height * 90 / 100
	for i, line := range lines {
		start := clampInt64(line.Start+shiftMs, 0, totalDurMs)
		end := clampInt64(line.End+shiftMs, 0, totalDurMs)
		if end <= start {
			continue
		}
		eventEnd := end
		var activeText string
		if len(line.Words) > 0 {
			first := line.Words[0].T + shiftMs
			if first < start {
				first = start
			}
			cursor := first
			var tb strings.Builder
			for _, w := range line.Words {
				ws := w.T + shiftMs
				we := ws + w.D
				if ws < cursor {
					ws = cursor
				}
				if ws > cursor {
					gap := (ws - cursor + 5) / 10
					if gap > 0 {
						tb.WriteString(fmt.Sprintf("{\\k%d}", gap))
					}
					cursor = ws
				}
				d := (we - cursor + 5) / 10
				if d < 1 {
					d = 1
				}
				tb.WriteString(fmt.Sprintf("{\\kf%d}%s", d, assEscape(w.Text)))
				cursor = we
			}
			eventEnd = clampInt64(maxInt64(end, cursor), 0, totalDurMs)
			if eventEnd <= start {
				eventEnd = start + 10
			}
			activeText = tb.String()
		} else {
			activeText = fmt.Sprintf("{\\fad(120,120)}%s", assEscape(line.Text))
		}
		b.WriteString(fmt.Sprintf("Dialogue: 0,%s,%s,Lyric,,0,0,0,,{\\an1\\pos(%d,%d)}%s\n",
			assTime(start), assTime(eventEnd), leftX, activeY, activeText))
		if i+1 < len(lines) {
			next := lines[i+1]
			nt := strings.TrimSpace(next.Text)
			if nt == "" && len(next.Words) > 0 {
				var sb strings.Builder
				for _, w := range next.Words {
					sb.WriteString(w.Text)
				}
				nt = strings.TrimSpace(sb.String())
			}
			if nt != "" {
				b.WriteString(fmt.Sprintf("Dialogue: 0,%s,%s,Next,,0,0,0,,{\\an3\\pos(%d,%d)\\fad(120,120)}%s\n",
					assTime(start), assTime(eventEnd), rightX, nextY, assEscape(nt)))
			}
		}
	}
	return b.String()
}

func assTime(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	cs := ms / 10
	h := cs / 360000
	cs %= 360000
	m := cs / 6000
	cs %= 6000
	s := cs / 100
	cs %= 100
	return fmt.Sprintf("%d:%02d:%02d.%02d", h, m, s, cs)
}

func assEscape(s string) string {
	r := strings.NewReplacer(
		"\\", "＼",
		"{", "｛",
		"}", "｝",
		"\n", " ",
		"\r", "",
	)
	return r.Replace(s)
}

func clampInt64(v, lo, hi int64) int64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
