package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// demoMVSource 用 ffmpeg 生成占位原始 MV：彩屏 + 音调 + 歌名/歌手 + 时间码。
// 接入真实 MV 源时可替换为下载/转封装实现。
type demoMVSource struct {
	cfg Config
}

func (demoMVSource) Name() string { return "demo" }

func (s demoMVSource) FetchMV(ctx context.Context, song *Song, outPath string, progress func(MVProgress)) error {
	report := func(stage string, pct int) {
		if progress != nil {
			progress(MVProgress{Stage: stage, Percent: pct})
		}
	}
	report("生成占位 MV", 2)
	if err := ctx.Err(); err != nil {
		return err
	}
	if abs, err := filepath.Abs(outPath); err == nil {
		outPath = abs
	}
	workDir, err := os.MkdirTemp("", "owk-demo-mv-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workDir)
	if err := os.WriteFile(filepath.Join(workDir, "title.txt"), []byte(song.Title), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(workDir, "artist.txt"), []byte(song.Artist+" · DEMO MV"), 0o644); err != nil {
		return err
	}
	durSec := fmt.Sprintf("%.3f", float64(song.DurationMs)/1000)
	color := song.Color
	if color == "" {
		color = "0x1b2440"
	}
	freq := song.Freq
	if freq <= 0 {
		freq = 440
	}
	font := "font='" + s.cfg.AssFont + "'"
	if s.cfg.FontFile != "" {
		font = "fontfile='" + s.cfg.FontFile + "'"
	}
	titleSize := s.cfg.Height / 10
	artistSize := s.cfg.Height / 19
	timeSize := s.cfg.Height / 21
	filter := fmt.Sprintf(
		"[0:v]drawtext=%s:textfile=title.txt:fontcolor=0xE6E6E6:fontsize=%d:x=(w-text_w)/2:y=(h-text_h)/2-%d,drawtext=%s:textfile=artist.txt:fontcolor=0x8C8C8C:fontsize=%d:x=(w-text_w)/2:y=h/2+%d,drawtext=%s:text='%%{pts\\:hms}':fontcolor=0x8C8C8C:fontsize=%d:x=%d:y=h-%d[v];[1:a]volume=0.12[a]",
		font, titleSize, s.cfg.Height/12,
		font, artistSize, s.cfg.Height/24,
		font, timeSize, s.cfg.Width/26, s.cfg.Height/9,
	)
	args := []string{
		"-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", fmt.Sprintf("color=c=%s:s=%dx%d:r=%d:d=%s", color, s.cfg.Width, s.cfg.Height, s.cfg.FPS, durSec),
		"-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=%d:sample_rate=48000:duration=%s", freq, durSec),
		"-filter_complex", filter,
		"-map", "[v]", "-map", "[a]",
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "28", "-pix_fmt", "yuv420p",
		"-r", strconv.Itoa(s.cfg.FPS), "-g", "60", "-keyint_min", "30", "-sc_threshold", "0",
		"-c:a", "aac", "-b:a", "128k", "-ar", "48000", "-ac", "2",
		"-t", durSec, "-movflags", "+faststart", outPath,
	}
	if err := runFFmpegCmdProgress(s.cfg, workDir, song.DurationMs, func(p int) {
		report("生成占位 MV", 2+p*96/100)
	}, args...); err != nil {
		return err
	}
	report("生成占位 MV", 100)
	if st, err := os.Stat(outPath); err != nil || st.Size() == 0 {
		return fmt.Errorf("demo MV 生成后文件为空: %s", strings.TrimSpace(outPath))
	}
	return nil
}
