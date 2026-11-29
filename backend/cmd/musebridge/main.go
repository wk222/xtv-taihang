// musebridge：把本机的 muse2api（免费视频通道）转成 tabtv 的 openai_video 协议。
//
// 用法：先起 muse2api（默认 127.0.0.1:18610，账号要已登录），再起本程序，然后在 tabtv 里加一个厂商：
// 协议 openai_video、地址 http://127.0.0.1:18611/v1、提交路径 /videos、查询路径 /videos/{taskId}；
// 厂商的密钥随便填（本程序只收本机连接）；设置里要打开 provider.allow_private_network。
//
// 只监听回环地址：它背后是你登录的 muse 账号，不能让局域网上的别人用。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:18611", "监听地址（只允许回环地址）")
	upstream := flag.String("upstream", "http://127.0.0.1:18610", "muse2api 地址")
	keyFile := flag.String("key-file", `D:\AI短剧\_candidates\muse2api\data\api_key`, "muse2api 密钥文件；环境变量 MUSE2API_KEY 优先")
	maxSecs := flag.Int("max-seconds", 10, "muse 单条实际上限（秒），超过就拒绝")
	flag.Parse()

	if err := requireLoopback(*listen); err != nil {
		fmt.Fprintln(os.Stderr, "拒绝启动：", err)
		os.Exit(2)
	}
	key, err := loadKey(*keyFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "拒绝启动：", err)
		os.Exit(2)
	}

	srv := &http.Server{Addr: *listen, Handler: newBridge(*upstream, key, *maxSecs).routes(), ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	log.Printf("musebridge 监听 %s，上游 %s，单条上限 %d 秒", *listen, *upstream, *maxSecs)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

// requireLoopback 只放行回环地址：这个接口能花 muse 账号的额度。
func requireLoopback(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("监听地址 %q 不对：%w", addr, err)
	}
	if host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("监听地址 %q 不是回环地址：它背后是你登录的 muse 账号，不能对外开放", addr)
}

// loadKey 取 muse2api 的密钥。错误信息里不带密钥内容。
func loadKey(file string) (string, error) {
	if k := strings.TrimSpace(os.Getenv("MUSE2API_KEY")); k != "" {
		return k, nil
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("读不到 muse2api 密钥文件 %s（也没有设环境变量 MUSE2API_KEY）：%w", file, err)
	}
	k := strings.TrimSpace(string(raw))
	if k == "" {
		return "", fmt.Errorf("muse2api 密钥文件 %s 是空的", file)
	}
	return k, nil
}
