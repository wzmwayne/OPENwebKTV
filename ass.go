package main

import (
	"fmt"
	"strings"
)

// buildASS 生成烧录进 MV 片段的 ASS 字幕（逐字 karaoke 或行级）。
// shiftMs 为额外时间平移（通常为 0；片头由 concat 拼在 MV 前面，不需要加片头时长）。
func buildASS(track *LyricTrack, shiftMs, totalDurMs int64, width, height int, fontName string) string {
	if fontName == "" {
		fontName = "Noto Sans CJK SC"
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
	fontSize := height / 14
	if fontSize < 24 {
		fontSize = 24
	}
	b.WriteString(fmt.Sprintf("Style: Lyric,%s,%d,&H0076F1FF,&H80FFFFFF,&H00000000,&H80000000,1,0,0,0,100,100,0,0,1,3,1,2,%d,%d,%d,1\n\n",
		fontName, fontSize, width/20, width/20, height/10))
	b.WriteString("[Events]\n")
	b.WriteString("Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n")
	if track == nil {
		return b.String()
	}
	shift := shiftMs + track.OffsetMs
	for _, line := range track.Lines {
		start := clampInt64(line.Start+shift, 0, totalDurMs)
		end := clampInt64(line.End+shift, 0, totalDurMs)
		if end <= start {
			continue
		}
		var text string
		if len(line.Words) > 0 {
			first := line.Words[0].T + shift
			if first < start {
				first = start
			}
			cursor := first
			var tb strings.Builder
			for _, w := range line.Words {
				ws := w.T + shift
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
			end = clampInt64(maxInt64(end, cursor), 0, totalDurMs)
			if end <= start {
				continue
			}
			text = tb.String()
		} else {
			text = fmt.Sprintf("{\\fad(120,120)}%s", assEscape(line.Text))
		}
		b.WriteString(fmt.Sprintf("Dialogue: 0,%s,%s,Lyric,,0,0,0,,%s\n", assTime(start), assTime(end), text))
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
