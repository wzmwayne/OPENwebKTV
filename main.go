package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func main() {
	cfg := LoadConfig()
	regen := flag.Bool("regen-assets", false, "用 ffmpeg 重新生成内置片头片尾到 assets/（之后需重新 go build）")
	flag.Parse()
	if *regen {
		if err := GenerateIntroOutroAssets(cfg, "assets"); err != nil {
			log.Fatalf("[owk] 生成片头片尾失败: %v", err)
		}
		log.Printf("[owk] 已重新生成 assets/intro.mp4 与 assets/outro.mp4，请重新 go build 以嵌入新资源")
		return
	}
	core, err := NewCore(cfg)
	if err != nil {
		log.Fatalf("[owk] 初始化失败: %v", err)
	}
	srv := NewServer(cfg, core)
	httpSrv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-stop
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(ctx)
		core.Close()
	}()
	log.Printf("[owk] 配置: %s", cfg.String())
	log.Printf("[owk] MV 页面: http://%s/mv/", displayAddr(cfg.Addr))
	log.Printf("[owk] 控制端: %s/mobile/  (成片右上角二维码指向此地址)", cfg.PublicURL)
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("[owk] 服务退出: %v", err)
	}
}

func displayAddr(addr string) string {
	if strings.HasPrefix(addr, ":") {
		return "127.0.0.1" + addr
	}
	return addr
}
