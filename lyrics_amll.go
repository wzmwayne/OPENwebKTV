package main

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// AMLL TTML DB 镜像：按网易云歌曲 ID 获取逐字 TTML。
const amllMirrorURL = "https://amll-ttml-db.stevexmh.net/ncm/"

type amllTTML struct {
	Body struct {
		Divs []amllDiv `xml:"div"`
	} `xml:"body"`
}

type amllDiv struct {
	Ps   []amllP   `xml:"p"`
	Divs []amllDiv `xml:"div"`
}

type amllP struct {
	Begin string     `xml:"begin,attr"`
	End   string     `xml:"end,attr"`
	Role  string     `xml:"role,attr"`
	Text  string     `xml:",chardata"`
	Spans []amllSpan `xml:"span"`
}

type amllSpan struct {
	Begin string     `xml:"begin,attr"`
	End   string     `xml:"end,attr"`
	Role  string     `xml:"role,attr"`
	Text  string     `xml:",chardata"`
	Spans []amllSpan `xml:"span"`
}

func parseAMLLTime(s string) (int64, bool) {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", "."))
	if s == "" {
		return 0, false
	}
	lower := strings.ToLower(s)
	if strings.HasSuffix(lower, "ms") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(lower, "ms"), 64)
		if err != nil {
			return 0, false
		}
		return int64(v), true
	}
	if strings.HasSuffix(lower, "s") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(lower, "s"), 64)
		if err != nil {
			return 0, false
		}
		return int64(v * 1000), true
	}
	parts := strings.Split(s, ":")
	nums := make([]float64, 0, len(parts))
	for _, part := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
		if err != nil {
			return 0, false
		}
		nums = append(nums, v)
	}
	switch len(nums) {
	case 1:
		return int64(nums[0] * 1000), true
	case 2:
		return int64((nums[0]*60 + nums[1]) * 1000), true
	case 3:
		return int64((nums[0]*3600 + nums[1]*60 + nums[2]) * 1000), true
	}
	return 0, false
}

func parseAMLLTTML(data []byte) []LyricLine {
	var doc amllTTML
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil
	}
	var lines []LyricLine
	var walk func(divs []amllDiv)
	walk = func(divs []amllDiv) {
		for _, div := range divs {
			walk(div.Divs)
			for _, p := range div.Ps {
				role := strings.ToLower(strings.TrimSpace(p.Role))
				if strings.HasPrefix(role, "x-") {
					continue
				}
				start, okStart := parseAMLLTime(p.Begin)
				if !okStart {
					continue
				}
				end, okEnd := parseAMLLTime(p.End)
				if !okEnd || end <= start {
					end = start + 5000
				}
				var words []Word
				var sb strings.Builder
				for _, sp := range p.Spans {
					spRole := strings.ToLower(strings.TrimSpace(sp.Role))
					if strings.HasPrefix(spRole, "x-") {
						continue
					}
					txt := sp.Text
					if txt == "" {
						for _, sub := range sp.Spans {
							txt += sub.Text
						}
					}
					if txt == "" {
						continue
					}
					ws, okBegin := parseAMLLTime(sp.Begin)
					if !okBegin {
						if len(words) > 0 {
							ws = words[len(words)-1].T + words[len(words)-1].D
						} else {
							ws = start
						}
					}
					we, okSpEnd := parseAMLLTime(sp.End)
					if !okSpEnd || we <= ws {
						we = ws + 1
					}
					words = append(words, Word{T: ws, D: maxInt64(we-ws, 1), Text: txt})
					sb.WriteString(txt)
					if we > end {
						end = we
					}
				}
				text := strings.TrimSpace(sb.String())
				if len(words) == 0 {
					text = strings.TrimSpace(p.Text)
					if text != "" {
						words = nil
					}
				}
				if text == "" || isNeteaseCreditLine(text) {
					continue
				}
				lines = append(lines, LyricLine{Start: start, End: end, Text: text, Words: words})
			}
		}
	}
	walk(doc.Body.Divs)
	// 按开始时间排序
	for i := 1; i < len(lines); i++ {
		for j := i; j > 0 && lines[j].Start < lines[j-1].Start; j-- {
			lines[j], lines[j-1] = lines[j-1], lines[j]
		}
	}
	return lines
}

func (p *neteaseProvider) fetchAMLLTTML(ctx context.Context, id int64) []LyricLine {
	if id == 0 {
		return nil
	}
	reqCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, fmt.Sprintf("%s%d", amllMirrorURL, id), nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", neUA)
	req.Header.Set("Accept", "application/ttml+xml, application/xml, text/xml, */*")
	client := p.client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil
	}
	return parseAMLLTTML(body)
}
