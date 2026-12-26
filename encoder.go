package main

import (
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type encoderSelection struct {
	Kind   string
	Device string
	Driver string
}

func (s encoderSelection) cacheKey() string {
	return s.Kind + "|" + s.Device + "|" + s.Driver
}

func (s encoderSelection) describe() string {
	if strings.HasPrefix(s.Kind, "h264_vaapi") {
		return s.Kind + " (device=" + s.Device + ", driver=" + s.Driver + ")"
	}
	return s.Kind
}

type encodeProfile struct {
	Kind              string
	DecodeInputArgs   []string // 放在视频输入前的硬件解码参数
	SoftwareInputArgs []string // 片头 / 软件解码时放在输入前的硬件编码设备参数
	VideoArgs         []string
	FilterTail        string // 滤镜链末尾的输出像素格式 / 上传方式
}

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
	case "h264_vaapi":
		return []string{
			"-c:v", "h264_vaapi", "-qp", "28", "-maxrate", "2M", "-bufsize", "4M",
			"-r", fps, "-g", "60",
		}
	default:
		return []string{
			"-c:v", "libx264", "-preset", "superfast", "-crf", "28", "-pix_fmt", "yuv420p",
			"-r", fps, "-g", "60",
		}
	}
}

func encoderProfileFor(sel encoderSelection, cfg Config) encodeProfile {
	p := encodeProfile{
		Kind:       sel.Kind,
		VideoArgs:  videoEncodeArgs(sel.Kind, cfg),
		FilterTail: "format=yuv420p",
	}
	if sel.Kind == "h264_vaapi" {
		p.FilterTail = "format=nv12,hwupload"
		// 硬件解码 + 硬件编码：ffmpeg 用同一个 VAAPI 设备；测试表明不需要额外 -vaapi_device。
		p.DecodeInputArgs = []string{"-hwaccel", "vaapi", "-hwaccel_device", sel.Device}
		// 片头没有视频输入，只做软件绘制 + 硬件编码，需要显式创建 VAAPI 设备。
		p.SoftwareInputArgs = []string{"-vaapi_device", sel.Device}
	}
	return p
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

func vaapiDevices() []string {
	if explicit := strings.TrimSpace(os.Getenv("OWK_VAAPI_DEVICE")); explicit != "" {
		return []string{explicit}
	}
	var out []string
	for _, pattern := range []string{"/dev/dri/card*", "/dev/dri/renderD*"} {
		matches, _ := filepath.Glob(pattern)
		out = append(out, matches...)
	}
	return out
}

func vaapiDrivers() []string {
	if explicit := strings.TrimSpace(os.Getenv("OWK_VAAPI_DRIVER")); explicit != "" {
		return []string{explicit}
	}
	var out []string
	seen := map[string]bool{}
	add := func(d string) {
		if seen[d] {
			return
		}
		seen[d] = true
		out = append(out, d)
	}
	if envDriver := strings.TrimSpace(os.Getenv("LIBVA_DRIVER_NAME")); envDriver != "" {
		add(envDriver)
	}
	// 老 Intel 平台通常用 i965；较新的平台用 iHD；留空则交给 libva 自动选择。
	add("i965")
	add("iHD")
	add("")
	return out
}

func envWithVAAPIDriver(driver string) []string {
	base := os.Environ()
	if driver == "" {
		return base
	}
	out := make([]string, 0, len(base)+1)
	for _, e := range base {
		if !strings.HasPrefix(e, "LIBVA_DRIVER_NAME=") {
			out = append(out, e)
		}
	}
	return append(out, "LIBVA_DRIVER_NAME="+driver)
}

func probeVAAPIEncoder(cfg Config) (encoderSelection, bool) {
	for _, device := range vaapiDevices() {
		for _, driver := range vaapiDrivers() {
			if probeVAAPIEncode(cfg, device, driver) {
				return encoderSelection{Kind: "h264_vaapi", Device: device, Driver: driver}, true
			}
		}
	}
	return encoderSelection{}, false
}

func probeVAAPIEncode(cfg Config, device, driver string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	args := []string{
		"-hide_banner", "-loglevel", "error",
		"-vaapi_device", device,
		"-f", "lavfi", "-i", "color=c=black:s=256x144:r=30:d=0.4",
		"-frames:v", "3",
		"-vf", "format=nv12,hwupload",
	}
	args = append(args, videoEncodeArgs("h264_vaapi", cfg)...)
	args = append(args, "-an", "-f", "null", "-")
	cmd := exec.CommandContext(ctx, cfg.FFmpeg, args...)
	cmd.Env = envWithVAAPIDriver(driver)
	if err := cmd.Run(); err != nil {
		return false
	}
	return ctx.Err() == nil
}

// detectVideoEncoder 按配置探测硬件编码器，失败时回退 libx264。
func detectVideoEncoder(cfg Config) encoderSelection {
	choice := strings.ToLower(strings.TrimSpace(cfg.VideoEncoder))
	if choice == "" || choice == "auto" {
		for _, kind := range []string{"h264_nvenc", "h264_qsv", "h264_amf"} {
			if probeVideoEncoder(cfg, kind) {
				return encoderSelection{Kind: kind}
			}
		}
		if sel, ok := probeVAAPIEncoder(cfg); ok {
			return sel
		}
		return encoderSelection{Kind: "libx264"}
	}
	if choice == "libx264" || choice == "software" || choice == "x264" || choice == "cpu" {
		return encoderSelection{Kind: "libx264"}
	}
	if choice == "h264_vaapi" {
		if sel, ok := probeVAAPIEncoder(cfg); ok {
			return sel
		}
		log.Printf("[owk] 指定的硬件编码器 h264_vaapi 不可用，回退 libx264")
		return encoderSelection{Kind: "libx264"}
	}
	if strings.HasPrefix(choice, "h264_") {
		if probeVideoEncoder(cfg, choice) {
			return encoderSelection{Kind: choice}
		}
		log.Printf("[owk] 指定的硬件编码器 %s 不可用，回退 libx264", choice)
		return encoderSelection{Kind: "libx264"}
	}
	log.Printf("[owk] 未知视频编码器 %q，回退 libx264", cfg.VideoEncoder)
	return encoderSelection{Kind: "libx264"}
}
