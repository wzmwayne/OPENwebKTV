package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const qrOverlayAlpha = "0.6"

// genIntroCard 生成独立 2s 片头卡片：二维码（半透明）+ 标题 + 播放列表前 5 首。
// 片头由独立缓存复用，与合成层分开；取消片尾，固定显示“当前播放”。
// 输出与 composeMV 使用相同的编码参数，便于 concat -c copy。
func genIntroCard(jobCtx context.Context, cfg Config, qrPath, workDir, outPath string, durMs int64, title string, list []string, videoArgs []string) error {
	if durMs <= 0 {
		durMs = 2000
	}
	if abs, err := filepath.Abs(outPath); err == nil {
		outPath = abs
	}
	if abs, err := filepath.Abs(qrPath); err == nil {
		qrPath = abs
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return err
	}
	prefix := strings.NewReplacer("/", "_", "\\", "_", " ", "_", ":", "_").Replace(strings.TrimSuffix(filepath.Base(outPath), filepath.Ext(outPath)))
	writeTxt := func(name, content string) (string, error) {
		file := prefix + "-" + name + ".txt"
		if err := os.WriteFile(filepath.Join(workDir, file), []byte(content), 0o644); err != nil {
			return "", err
		}
		return file, nil
	}
	title = sanitizeDisplayText(title)
	brandFile, err := writeTxt("brand", "OPENwebKTV")
	if err != nil {
		return err
	}
	labelFile, err := writeTxt("label", "当前播放")
	if err != nil {
		return err
	}
	titleFile, err := writeTxt("title", title)
	if err != nil {
		return err
	}
	headFile, err := writeTxt("head", "播放列表前 5 首")
	if err != nil {
		return err
	}
	if len(list) == 0 {
		list = []string{"（播放列表为空）"}
	}
	if len(list) > 5 {
		list = list[:5]
	}
	cleanList := make([]string, 0, len(list))
	for _, t := range list {
		cleanList = append(cleanList, sanitizeDisplayText(t))
	}
	list = cleanList
	font := "font='" + cfg.AssFont + "'"
	if cfg.FontFile != "" {
		font = "fontfile='" + cfg.FontFile + "'"
	}
	x := cfg.Width / 16
	brandSize := cfg.Height / 26
	labelSize := cfg.Height / 24
	titleSize := cfg.Height / 13
	headSize := cfg.Height / 26
	itemSize := cfg.Height / 22
	itemStep := cfg.Height / 14
	// 标题较长时缩小字号，避免压到右上角二维码
	if n := len([]rune(title)); n > 12 {
		titleSize = cfg.Height / 18
	}
	qrSize := cfg.Height / 4
	if qrSize < 80 {
		qrSize = 80
	}
	pad := cfg.Height / 30
	if pad < 12 {
		pad = 12
	}
	availTitle := cfg.Width - x - qrSize - 4*pad
	title = fitDisplayText(title, availTitle, titleSize)
	if err := os.WriteFile(filepath.Join(workDir, titleFile), []byte(title), 0o644); err != nil {
		return err
	}
	availItem := cfg.Width - (x + cfg.Width/48) - 2*pad
	items := make([]string, 0, len(list))
	for i, t := range list {
		lineText := fitDisplayText(sanitizeDisplayText(fmt.Sprintf("%d. %s", i+1, t)), availItem, itemSize)
		file, err := writeTxt("item"+strconv.Itoa(i), lineText)
		if err != nil {
			return err
		}
		items = append(items, file)
	}
	durSec := fmt.Sprintf("%.3f", float64(durMs)/1000)
	fadeOut := float64(durMs)/1000 - 0.3
	if fadeOut < 0 {
		fadeOut = 0
	}
	var chain strings.Builder
	fmt.Fprintf(&chain, "[0:v]drawtext=%s:textfile=%s:fontcolor=0x8C8C8C:fontsize=%d:x=%d:y=%d", font, brandFile, brandSize, x, cfg.Height/18)
	fmt.Fprintf(&chain, ",drawtext=%s:textfile=%s:fontcolor=0x8C8C8C:fontsize=%d:x=%d:y=%d", font, labelFile, labelSize, x, cfg.Height*18/100)
	fmt.Fprintf(&chain, ",drawtext=%s:textfile=%s:fontcolor=0xE6E6E6:fontsize=%d:x=%d:y=%d", font, titleFile, titleSize, x, cfg.Height*24/100)
	fmt.Fprintf(&chain, ",drawtext=%s:textfile=%s:fontcolor=0x8C8C8C:fontsize=%d:x=%d:y=%d", font, headFile, headSize, x, cfg.Height*42/100)
	itemY := cfg.Height * 48 / 100
	for i, file := range items {
		fmt.Fprintf(&chain, ",drawtext=%s:textfile=%s:fontcolor=0xE6E6E6:fontsize=%d:x=%d:y=%d", font, file, itemSize, x+cfg.Width/48, itemY+i*itemStep)
	}
	fmt.Fprintf(&chain, ",fade=t=in:st=0:d=0.2,fade=t=out:st=%.3f:d=0.3[base]", fadeOut)
	fmt.Fprintf(&chain, ";[2:v]format=rgba,scale=%d:%d,colorchannelmixer=aa=%s[q];[base][q]overlay=W-w-%d:%d,format=yuv420p[v]",
		qrSize, qrSize, qrOverlayAlpha, pad, pad)
	args := []string{
		"-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", fmt.Sprintf("color=c=0x0e0e0e:s=%dx%d:r=%d:d=%s", cfg.Width, cfg.Height, cfg.FPS, durSec),
		"-f", "lavfi", "-i", fmt.Sprintf("anullsrc=r=48000:cl=stereo:d=%s", durSec),
		"-i", qrPath,
		"-filter_complex", chain.String(),
		"-map", "[v]", "-map", "1:a",
	}
	args = append(args, videoArgs...)
	args = append(args,
		"-c:a", "aac", "-b:a", "128k", "-ar", "48000", "-ac", "2",
		"-t", durSec, outPath,
	)
	return runFFmpegCmdContext(jobCtx, cfg, workDir, args...)
}
