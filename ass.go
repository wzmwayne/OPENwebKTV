package main

import (
	"fmt"
	"strings"
)

func assTextUnits(s string) float64 {
	total := 0.0
	for _, r := range s {
		total += displayRuneUnits(r)
	}
	return total
}

func assLineUnits(line LyricLine) float64 {
	if len(line.Words) > 0 {
		total := 0.0
		for _, w := range line.Words {
			total += assTextUnits(w.Text)
		}
		return total
	}
	return assTextUnits(line.Text)
}

func assNextText(line LyricLine) string {
	nt := strings.TrimSpace(line.Text)
	if nt == "" && len(line.Words) > 0 {
		var sb strings.Builder
		for _, w := range line.Words {
			sb.WriteString(w.Text)
		}
		nt = strings.TrimSpace(sb.String())
	}
	return nt
}

// assWrapPlain 按估算宽度换行（插入 ASS 的 \N），单元格字体大小已知时保证同字号。
func assWrapPlain(text string, maxUnits float64) string {
	if maxUnits <= 0 {
		return assEscape(text)
	}
	var out strings.Builder
	var cur strings.Builder
	curUnits := 0.0
	flush := func() {
		if cur.Len() > 0 {
			out.WriteString(assEscape(cur.String()))
			cur.Reset()
			curUnits = 0
		}
	}
	for _, r := range strings.TrimSpace(text) {
		w := displayRuneUnits(r)
		if curUnits > 0 && curUnits+w > maxUnits {
			flush()
			out.WriteString("\\N")
		}
		cur.WriteRune(r)
		curUnits += w
	}
	flush()
	return out.String()
}

// buildASS 生成烧录进 MV 片段的 ASS 字幕。
// 版式：两行左右排列（左上 + 右下），歌词行**交替作为焦点**：
// 偶数行焦点在左上、下一句在右下；奇数行焦点在右下、下一句在左上。
// 焦点与预览同字号（当前为旧的 2 倍大小，不再有大小差距）。长句自动插入 \N 换行。
func buildASS(track *LyricTrack, shiftMs, totalDurMs int64, width, height int, fontName string) string {
	if fontName == "" {
		fontName = "Noto Sans CJK SC"
	}
	baseSize := height * 2 / 11 // 720p -> 约 130px，为此前 65px 的 2 倍
	if baseSize < 32 {
		baseSize = 32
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
		fontName, baseSize))
	b.WriteString(fmt.Sprintf("Style: Next,%s,%d,&H00B8B8B8,&H00B8B8B8,&H00000000,&H80000000,1,0,0,0,100,100,0,0,1,3,1,3,0,0,0,1\n\n",
		fontName, baseSize))
	b.WriteString("[Events]\n")
	b.WriteString("Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n")
	if track == nil {
		return b.String()
	}
	lines := presentLines(track)
	marginX := width / 32
	availWidth := float64(width - 2*marginX)
	row1X := marginX
	row1Y := height * 48 / 100
	row2X := width - marginX
	row2Y := height * 96 / 100
	for i, line := range lines {
		start := clampInt64(line.Start+shiftMs, 0, totalDurMs)
		end := clampInt64(line.End+shiftMs, 0, totalDurMs)
		if end <= start {
			continue
		}
		// 焦点行与下一句共用同一字号：默认 2 倍大小，超长句对按两行能放下缩小字号
		pairUnits := assLineUnits(line)
		if i+1 < len(lines) {
			if u := assLineUnits(lines[i+1]); u > pairUnits {
				pairUnits = u
			}
		}
		fontSize := baseSize
		baseMaxUnits := availWidth / float64(baseSize)
		if pairUnits > baseMaxUnits*2 {
			// 先尝试按 2 行放下；若字号会小于 96px，则允许最多 3 行并放大字号（3 行在 720p 下可同时容纳两组）
			fs2 := int(availWidth * 2 / pairUnits)
			if fs2 > baseSize {
				fs2 = baseSize
			}
			if fs2 < 96 {
				fs3 := int(availWidth * 3 / pairUnits)
				if fs3 > baseSize {
					fs3 = baseSize
				}
				if fs3 > 100 {
					fs3 = 100
				}
				if fs3 > fs2 {
					fs2 = fs3
				}
			}
			if fs2 < 48 {
				fs2 = 48
			}
			if fs2 < fontSize {
				fontSize = fs2
			}
		}
		unitsPerLine := availWidth / float64(fontSize)

		focusLeft := i%2 == 0 // 偶数行焦点左上，奇数行焦点右下
		var focusPos, nextPos string
		if focusLeft {
			focusPos = fmt.Sprintf("\\an1\\pos(%d,%d)", row1X, row1Y)
			nextPos = fmt.Sprintf("\\an3\\pos(%d,%d)", row2X, row2Y)
		} else {
			focusPos = fmt.Sprintf("\\an3\\pos(%d,%d)", row2X, row2Y)
			nextPos = fmt.Sprintf("\\an1\\pos(%d,%d)", row1X, row1Y)
		}

		eventEnd := end
		var activeText string
		if len(line.Words) > 0 {
			first := line.Words[0].T + shiftMs
			if first < start {
				first = start
			}
			cursor := first
			curUnits := 0.0
			var tb strings.Builder
			for _, w := range line.Words {
				wUnits := assTextUnits(w.Text)
				if curUnits > 0 && curUnits+wUnits > unitsPerLine {
					tb.WriteString("\\N")
					curUnits = 0
				}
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
				curUnits += wUnits
			}
			eventEnd = clampInt64(maxInt64(end, cursor), 0, totalDurMs)
			if eventEnd <= start {
				eventEnd = start + 10
			}
			activeText = tb.String()
		} else {
			activeText = fmt.Sprintf("{\\fad(100,100)}%s", assWrapPlain(line.Text, unitsPerLine))
		}
		// 保持显示到下一句开始（最后一句保持到视频结束）；这句唱完后只取消高亮，不清空两行。
		pairEnd := totalDurMs
		if i+1 < len(lines) {
			if ns := clampInt64(lines[i+1].Start+shiftMs, 0, totalDurMs); ns > start {
				pairEnd = ns
			}
		}
		highlightEnd := eventEnd
		if highlightEnd > pairEnd {
			highlightEnd = pairEnd
		}
		if highlightEnd <= start {
			continue
		}
		prefix := fmt.Sprintf("{\\fs%d%s}", fontSize, focusPos)
		b.WriteString(fmt.Sprintf("Dialogue: 0,%s,%s,Lyric,,0,0,0,,%s%s\n",
			assTime(start), assTime(highlightEnd), prefix, activeText))

		if i+1 < len(lines) {
			nt := assNextText(lines[i+1])
			if nt != "" && pairEnd > start {
				nextPrefix := fmt.Sprintf("{\\fs%d%s\\fad(120,120)}", fontSize, nextPos)
				b.WriteString(fmt.Sprintf("Dialogue: 0,%s,%s,Next,,0,0,0,,%s%s\n",
					assTime(start), assTime(pairEnd), nextPrefix, assWrapPlain(nt, unitsPerLine)))
			}
		}
		// 高亮结束后：保持焦点行可见（变暗、无逐字高亮），直到下一句开始
		if pairEnd > highlightEnd {
			if ht := assNextText(line); ht != "" {
				holdPrefix := fmt.Sprintf("{\\fs%d%s\\fad(80,80)}", fontSize, focusPos)
				b.WriteString(fmt.Sprintf("Dialogue: 0,%s,%s,Next,,0,0,0,,%s%s\n",
					assTime(highlightEnd), assTime(pairEnd), holdPrefix, assWrapPlain(ht, unitsPerLine)))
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
