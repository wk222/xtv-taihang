// Command fakeupstream 是一个最小的 OpenAI Video 兼容「假上游」，只用于开发与浏览器端到端验证（太行二开）。
//
// 它的用处是让「花钱」这件事可以被数出来：真实上游每提交一次就是一次计费，所以验收口径是
// **上游被提交了几次**，而不是库里有几行。假上游把次数放在 `GET /_stats`。
//
//	go run ./cmd/fakeupstream -addr 127.0.0.1:18090            # 查询两次后完成（默认）
//	go run ./cmd/fakeupstream -complete-after 5                # 查询 5 次后才完成（观察「生成中」）
//	go run ./cmd/fakeupstream -chat-delay 1500ms               # 评审会的每次发言等 1.5 秒（见 chat.go）
//	curl http://127.0.0.1:18090/_stats                         # {"submits":N,"polls":M,"critics":C,"revisers":R}
//
// 接口（与 backend/desktop/gate_e2e_test.go 里的假上游一致）：
//
//	POST /v1/videos              提交 → {"id","status":"queued"}
//	GET  /v1/videos/{id}         查询 → 先 queued，之后 completed（带 result_url）
//	GET  /v1/videos/{id}/content 成片（一段 1 秒的 mp4）
//	POST /v1/chat/completions    评审会的发言（OpenAI Chat 兼容，剧本见 chat.go）
//
// ⚠️ 只监听本机地址；没有任何鉴权。后端要出网到它，需要允许内网上游（环境变量 SEEAITV_DEV_ALLOW_PRIVATE_NETWORK=true）。
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

//go:embed one_second.mp4
var sampleMP4 []byte

type server struct {
	completeAfter int32
	chatDelay     time.Duration // 评审会每次发言前等多久
	submits       atomic.Int32
	polls         atomic.Int32
	critics       atomic.Int32 // 评审发言次数
	revisers      atomic.Int32 // 修改员发言次数
	seq           atomic.Int32
	tasks         sync.Map // 任务号 → *atomic.Int32（被查询次数）
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/_stats", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]int32{
			"submits": s.submits.Load(), "polls": s.polls.Load(),
			"critics": s.critics.Load(), "revisers": s.revisers.Load(),
		})
	})
	mux.HandleFunc("/v1/chat/completions", s.chat)
	mux.HandleFunc("/v1/videos", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		s.submits.Add(1)
		id := fmt.Sprintf("fake-%d", s.seq.Add(1))
		s.tasks.Store(id, new(atomic.Int32))
		log.Printf("提交 #%d → %s", s.submits.Load(), id)
		writeJSON(w, map[string]any{"id": id, "object": "video", "status": "queued"})
	})
	mux.HandleFunc("/v1/videos/", func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/v1/videos/")
		if id, ok := strings.CutSuffix(rest, "/content"); ok {
			if _, known := s.tasks.Load(id); !known {
				http.Error(w, "任务不存在", http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(sampleMP4)
			return
		}
		v, ok := s.tasks.Load(rest)
		if !ok {
			http.Error(w, "任务不存在", http.StatusNotFound)
			return
		}
		s.polls.Add(1)
		if n := v.(*atomic.Int32).Add(1); n < s.completeAfter {
			writeJSON(w, map[string]any{"id": rest, "status": "queued"})
			return
		}
		writeJSON(w, map[string]any{"id": rest, "status": "completed", "progress": 100,
			"result_url": "/v1/videos/" + rest + "/content", "requires_auth": true})
	})
	return mux
}

func main() {
	addr := flag.String("addr", "127.0.0.1:18090", "监听地址（只允许本机地址）")
	after := flag.Int("complete-after", 2, "被查询多少次之后返回 completed（至少 1）")
	chatDelay := flag.Duration("chat-delay", 0, "评审会的每次发言前等多久（浏览器验收时放慢，才看得到「评审中」）")
	flag.Parse()
	host, _, err := net.SplitHostPort(*addr)
	if err != nil || (host != "127.0.0.1" && host != "localhost" && host != "::1") {
		log.Fatalf("只允许监听本机地址：%s", *addr)
	}
	s := &server{completeAfter: int32(max(*after, 1)), chatDelay: *chatDelay}
	srv := &http.Server{Addr: *addr, Handler: s.routes(), ReadHeaderTimeout: 10 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("监听失败：%v", err)
			stop()
		}
	}()
	log.Printf("假上游已就绪 %s（查询 %d 次后完成）", *addr, s.completeAfter)
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)
}
