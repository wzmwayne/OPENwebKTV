package main

import (
	"context"
	"log"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// videoEncodeArgs 返回视频编码参数；硬件编码只替换编码器，滤镜链仍在软件侧完成。
// 默认使用 superfast + CRF 28：比 veryfast 更快，同时通过较高 CRF 控制文件体积。
func videoEncodeArgs(kind string, cfg Config) []string {
	fps := strconv.Itoa(cfg.FPS)
	switch kind {
	case "h264_nvenc":
		return []string{
			"-c:v", "h264_nvenc", "-preset", "p3", "-rc", "vbr", "-cq", "30", "-b:v", "0",
			"-maxrate", "2M", "-bufsize", "4M", "-pix_fmt", "yuv420p", "-r", fps, "-g", "60",
		}
	case "h264_qsv":
		return []string{
			"-c:v", "h264_qsv", "-preset", "veryfast", "-global_quality", "30", "-look_ahead", "0",
			"-maxrate", "2M", "-bufsize", "4M", "-pix_fmt", "nv12", "-r", fps, "-g", "60",
		}
	case "h264_amf":
		return []string{
			"-c:v", "h264_amf", "-quality", "speed", "-rc", "vbr", "-b:v", "1500k",
			"-maxrate", "2M", "-bufsize", "4M", "-pix_fmt", "yuv420p", "-r", fps, "-g", "60",
		}
	default:
		return []string{
			"-c:v", "libx264", "-preset", "superfast", "-crf", "28", "-pix_fmt", "yuv420p",
			"-r", fps, "-g", "60",
		}
	}
}

func probeVideoEncoder(cfg Config, kind string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	args := []string{
		"-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=black:s=256x144:r=30:d=0.4",
		"-frames:v", "3",
	}
	args = append(args, videoEncodeArgs(kind, cfg)...)
	args = append(args, "-an", "-f", "null", "-")
	cmd := exec.CommandContext(ctx, cfg.FFmpeg, args...)
	if err := cmd.Run(); err != nil {
		return false
	}
	return ctx.Err() == nil
}

// detectVideoEncoder 按配置探测硬件编码器，失败时回退 libx264。
func detectVideoEncoder(cfg Config) string {
	choice := strings.ToLower(strings.TrimSpace(cfg.VideoEncoder))
	if choice == "" || choice == "auto" {
		for _, kind := range []string{"h264_nvenc", "h264_qsv", "h264_amf"} {
			if probeVideoEncoder(cfg, kind) {
				return kind
			}
		}
		return "libx264"
	}
	if choice == "libx264" || choice == "software" || choice == "x264" || choice == "cpu" {
		return "libx264"
	}
	if strings.HasPrefix(choice, "h264_") {
		if probeVideoEncoder(cfg, choice) {
			return choice
		}
		log.Printf("[owk] 指定的硬件编码器 %s 不可用，回退 libx264", choice)
		return "libx264"
	}
	log.Printf("[owk] 未知视频编码器 %q，回退 libx264", cfg.VideoEncoder)
	return "libx264"
}
