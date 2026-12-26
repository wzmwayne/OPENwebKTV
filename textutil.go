package main

import (
	"strings"
	"unicode"
)

// mapMathAlnum 把 Unicode 数学字母数字（如 𝐇𝐢-𝐑𝐞𝐬）映射回普通 ASCII，避免字体缺字显示成方块。
func mapMathAlnum(r rune) (rune, bool) {
	blocks := [][2]rune{
		{0x1D400, 0x1D41A}, {0x1D434, 0x1D44E}, {0x1D468, 0x1D482}, {0x1D49C, 0x1D4B6},
		{0x1D4D0, 0x1D4EA}, {0x1D504, 0x1D51E}, {0x1D538, 0x1D552}, {0x1D56C, 0x1D586},
		{0x1D5A0, 0x1D5BA}, {0x1D5D4, 0x1D5EE}, {0x1D608, 0x1D622}, {0x1D63C, 0x1D656},
		{0x1D670, 0x1D68A},
	}
	for _, b := range blocks {
		if r >= b[0] && r < b[0]+26 {
			return 'A' + (r - b[0]), true
		}
		if r >= b[1] && r < b[1]+26 {
			return 'a' + (r - b[1]), true
		}
	}
	for _, base := range []rune{0x1D7CE, 0x1D7D8, 0x1D7E2, 0x1D7EC, 0x1D7F6} {
		if r >= base && r < base+10 {
			return '0' + (r - base), true
		}
	}
	letterlike := map[rune]rune{
		'ℬ': 'B', 'ℰ': 'E', 'ℱ': 'F', 'ℋ': 'H', 'ℐ': 'I', 'ℒ': 'L', 'ℳ': 'M', 'ℛ': 'R',
		'ℭ': 'C', 'ℌ': 'H', 'ℑ': 'I', 'ℜ': 'R', 'ℨ': 'Z',
		'ℂ': 'C', 'ℍ': 'H', 'ℕ': 'N', 'ℙ': 'P', 'ℚ': 'Q', 'ℝ': 'R', 'ℤ': 'Z',
	}
	if v, ok := letterlike[r]; ok {
		return v, true
	}
	return 0, false
}

func isEmojiOrControl(r rune) bool {
	if r == '\u200b' || r == '\u200c' || r == '\u200d' || r == '\ufeff' || (r >= 0xFE00 && r <= 0xFE0F) {
		return true
	}
	switch {
	case r >= 0x1F000 && r <= 0x1FAFF:
		return true
	case r >= 0x2600 && r <= 0x27BF:
		return true
	case r >= 0x2300 && r <= 0x23FF:
		return true
	case r >= 0x2B00 && r <= 0x2BFF:
		return true
	case r >= 0x25A0 && r <= 0x25FF:
		return true
	case r >= 0x2190 && r <= 0x21FF:
		return true
	}
	return false
}

// sanitizeDisplayText 清理用于绘制/展示的标题：数学字母转 ASCII、去 emoji/控制符、压缩空白。
func sanitizeDisplayText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if mapped, ok := mapMathAlnum(r); ok {
			b.WriteRune(mapped)
			continue
		}
		if r == '\n' || r == '\r' || r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if isEmojiOrControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func displayRuneUnits(r rune) float64 {
	if r < 128 {
		if unicode.IsUpper(r) || unicode.IsDigit(r) {
			return 0.62
		}
		return 0.54
	}
	if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) {
		return 1.0
	}
	return 0.9
}

// fitDisplayText 按估算宽度截断文本并追加省略号（fontSize 为像素字号）。
func fitDisplayText(s string, maxWidthPx, fontSize int) string {
	if s == "" || maxWidthPx <= 0 || fontSize <= 0 {
		return s
	}
	maxUnits := float64(maxWidthPx) / float64(fontSize)
	runes := []rune(s)
	widths := make([]float64, len(runes))
	total := 0.0
	for i, r := range runes {
		w := displayRuneUnits(r)
		widths[i] = w
		total += w
	}
	if total <= maxUnits {
		return s
	}
	limit := maxUnits - 0.9
	if limit < 1 {
		limit = 1
	}
	var b strings.Builder
	used := 0.0
	for i, r := range runes {
		if used+widths[i] > limit {
			break
		}
		b.WriteRune(r)
		used += widths[i]
	}
	return strings.TrimRight(b.String(), " ") + "…"
}
