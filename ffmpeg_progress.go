package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// runFFmpegCmdProgress 运行 ffmpeg 并通过 -progress 解析输出进度（0-100）。
func runFFmpegCmdProgress(jobCtx context.Context, cfg Config, dir string, totalMs int64, onProgress func(int), args ...string) error {
	cmdArgs := append([]string{"-progress", "pipe:1", "-nostats"}, args...)
	cmd := exec.CommandContext(jobCtx, cfg.FFmpeg, cmdArgs...)
	cmd.Dir = dir
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	lastPct := -1
	var lastAt time.Time
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "progress=") {
			if strings.TrimSpace(strings.TrimPrefix(line, "progress=")) == "end" && onProgress != nil {
				onProgress(100)
			}
			continue
		}
		if totalMs <= 0 || onProgress == nil {
			continue
		}
		if !strings.HasPrefix(line, "out_time_us=") && !strings.HasPrefix(line, "out_time_ms=") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		v, err := strconv.ParseInt(strings.TrimSpace(line[eq+1:]), 10, 64)
		if err != nil {
			continue
		}
		ms := v / 1000
		pct := int(ms * 100 / totalMs)
		if pct < 0 {
			pct = 0
		}
		if pct > 100 {
			pct = 100
		}
		now := time.Now()
		if pct != lastPct && (now.Sub(lastAt) >= 150*time.Millisecond || pct >= 100 || lastPct < 0) {
			lastAt = now
			lastPct = pct
			onProgress(pct)
		}
	}
	waitErr := cmd.Wait()
	if jobCtx.Err() != nil {
		return jobCtx.Err()
	}
	if waitErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 2000 {
			msg = msg[len(msg)-2000:]
		}
		return fmt.Errorf("ffmpeg: %w: %s", waitErr, msg)
	}
	return nil
}

// runFFmpegCmdContext 运行 ffmpeg 并支持取消（用于片头生成等短任务）。
func runFFmpegCmdContext(jobCtx context.Context, cfg Config, dir string, args ...string) error {
	cmd := exec.CommandContext(jobCtx, cfg.FFmpeg, args...)
	cmd.Dir = dir
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Run(); err != nil {
		if jobCtx.Err() != nil {
			return jobCtx.Err()
		}
		msg := strings.TrimSpace(buf.String())
		if len(msg) > 2000 {
			msg = msg[len(msg)-2000:]
		}
		return fmt.Errorf("ffmpeg: %w: %s", err, msg)
	}
	return nil
}
