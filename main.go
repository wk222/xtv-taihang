// tabtv 桌面应用入口（dev/01 TTD-1、§4）。Wails v3。
package main

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/li904338203/tabtv/app"
	"github.com/li904338203/tabtv/backend/desktop"
)

// 前端产物：Nuxt `ssr:false` + `nuxi generate` 输出到 frontend/.output/public。
//
//go:embed all:frontend/.output/public
var embedded embed.FS

func main() {
	assets, err := fs.Sub(embedded, "frontend/.output/public")
	if err != nil {
		log.Fatal(err)
	}

	dirs, _ := desktop.Dirs() // 失败也要拿到默认位置给错误页显示；真正的错误由 Boot 报
	logger, closeLog := desktop.OpenLog(dirs)
	defer closeLog()

	var (
		mu     sync.Mutex
		cur    *desktop.Runtime
		wapp   *application.App // application.New 之后才有；boot 只在 app.Run 里被调用，那时已赋值
		win    *application.WebviewWindow
		forced atomic.Bool // 这次退出不再询问（关机、收到信号、安装更新、已确认退出）
	)
	shutdown := func() {
		mu.Lock()
		defer mu.Unlock()
		if cur != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			cur.Close(ctx)
			cancel()
			cur = nil
		}
	}
	boot := func(ctx context.Context) (http.Handler, error) {
		shutdown() // 重试时先收掉上一次的半成品
		rt, err := desktop.Boot(ctx, logger)
		if err != nil {
			logger.Error("启动失败", "err", err)
			return nil, err
		}
		// 实时事件：经 Wails 事件通道交给前端（替代来源系统的 /ws/events，dev/01 TTD-3）。
		rt.OnEvent(func(topic string, payload []byte) {
			wapp.Event.Emit(app.EventName, app.Event{Topic: topic, Payload: payload})
		})
		mu.Lock()
		cur = rt
		mu.Unlock()
		return rt.Handler, nil
	}
	a := app.New(boot, dirs.Root, dirs.Logs)
	ctxOf := app.ContextOf(a)
	runtimeNow := func() *desktop.Runtime {
		mu.Lock()
		defer mu.Unlock()
		return cur
	}
	guard := &app.CloseGuard{
		Active: func(ctx context.Context) (int, error) {
			rt := runtimeNow()
			if rt == nil {
				return 0, nil
			}
			w, err := rt.ActiveWork(ctx)
			return w.Total(), err
		},
		AlwaysMinimize: func() bool {
			rt := runtimeNow()
			return rt != nil && rt.CloseAlwaysMinimize()
		},
		SetAlwaysMinimize: func(ctx context.Context, on bool) {
			if rt := runtimeNow(); rt != nil {
				if err := rt.SetCloseAlwaysMinimize(ctx, on); err != nil {
					logger.Warn("保存「总是最小化」失败", "err", err)
				}
			}
		},
		Ask: func(_ context.Context, active int) app.CloseChoice { return askClose(wapp, win, active) },
		Minimize: func(context.Context) {
			if win != nil {
				win.Minimise()
			}
		},
	}
	// quit 走正常退出路径：先标记「不再询问」，再让应用退出（OnShutdown 会停后台、停内嵌 PG）。
	quit := func() {
		forced.Store(true)
		guard.ForceQuit()
		if wapp != nil {
			wapp.Quit()
			return
		}
		shutdown()
		os.Exit(0)
	}
	// 自动更新（TT-T-31）：只访问 GitHub Releases；「自动检查」关掉时不发任何请求。
	bi := desktop.BuildInfo()
	app.ConfigureUpdate(a, app.UpdateConfig{
		Current: bi.Version, Commit: bi.Commit, BuildTime: bi.BuildTime,
		Quit: quit, // 安装器 / 新版本要接手：不再询问「还有任务在跑」
		Emit: func(info app.UpdateInfo) {
			if wapp != nil {
				wapp.Event.Emit(app.UpdateEventName, info)
			}
		},
	})
	go app.RunUpdateLoop(context.Background(), a, func() bool {
		rt := runtimeNow()
		return rt != nil && rt.UpdateAutoCheck()
	})

	// 系统关机 / 注销 / kill：走同一条退出路径，不询问（TT-T-30）。
	// ⚠️ 不接的话 Go 默认直接结束进程，OnShutdown 不会被调用，内嵌 PG 被强杀，下次启动要做崩溃恢复。
	// v3 自带的信号处理会走「关窗口」的询问流程，所以关掉它，用这里的。
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-sig
		quit()
	}()

	wapp = application.New(application.Options{
		Name: "tabtv",
		Assets: application.AssetOptions{
			Handler:    app.StaticWithSPA(assets),
			Middleware: chain(runtimeJS(assets), app.SaveMiddleware(), app.APIMiddleware(app.WithProbe(a.API()))),
		},
		Services:                    []application.Service{application.NewService(a)},
		OnShutdown:                  shutdown,
		DisableDefaultSignalHandler: true,
		Windows:                     application.WindowsOptions{AdditionalBrowserArgs: debugBrowserArgs()},
		// 只运行一个实例：两个进程抢同一个数据目录与 PG 集群会损坏数据。
		// 第二次打开应用时把已有窗口唤起（也是「最小化后台继续」之后找回窗口的入口）。
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "com.tabtv.app",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				if win != nil {
					win.UnMinimise()
					win.Show()
					win.Focus()
				}
			},
		},
	})
	win = wapp.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "main", Title: "tabtv", URL: "/",
		Width: 1440, Height: 900, MinWidth: 1024, MinHeight: 680,
	})
	// 关窗口：有任务在跑时先问（v3 的关闭钩子是同步的、对话框要等用户点，所以先拦下，在另一个 goroutine 里问）。
	var asking atomic.Bool
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if forced.Load() {
			return
		}
		e.Cancel()
		if !asking.CompareAndSwap(false, true) {
			return // 询问框已经开着
		}
		go func() {
			defer asking.Store(false)
			ctx := ctxOf()
			if ctx == nil {
				ctx = context.Background()
			}
			if guard.BeforeClose(ctx) {
				return // 最小化了或取消了
			}
			quit()
		}()
	})

	if err := wapp.Run(); err != nil {
		log.Fatal(err)
	}
}

// askClose 在有任务进行时询问关闭方式。四个自定义按钮（Windows 靠 TaskDialog，需要清单里声明 comctl32 v6，
// 见 build/windows/；万一不可用 v3 会退回两键的 MessageBox）。对话框是模态的，Show 在用户选完才返回。
func askClose(wapp *application.App, win *application.WebviewWindow, active int) app.CloseChoice {
	if wapp == nil {
		return app.CloseCancel
	}
	choice := app.CloseCancel // 用 Esc / 关闭按钮关掉对话框：当作没关
	d := wapp.Dialog.Question().SetTitle("关闭 tabtv").
		SetMessage(fmt.Sprintf("还有 %d 项任务正在进行。\n\n最小化后任务会在后台跑完；退出的话进行中的任务会在下次启动时继续。", active))
	keep := d.AddButton("最小化，任务继续")
	keep.OnClick(func() { choice = app.CloseMinimize })
	always := d.AddButton("总是最小化")
	always.OnClick(func() { choice = app.CloseMinimizeAlways })
	exit := d.AddButton("仍然退出")
	exit.OnClick(func() { choice = app.CloseQuit })
	cancel := d.AddButton("取消")
	cancel.OnClick(func() { choice = app.CloseCancel })
	d.SetDefaultButton(keep).SetCancelButton(cancel)
	if win != nil {
		d.AttachToWindow(win)
	}
	d.Show()
	return choice
}

// debugBrowserArgs 排错用：设置 TABTV_WEBVIEW_DEBUG_PORT 时打开 WebView2 的远程调试口
// （v3 自己指定浏览器参数，WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS 环境变量不再生效）。
// 配合 taihang/scripts/cdp_eval.mjs 查白屏；不设置就是空，正式使用无影响。
func debugBrowserArgs() []string {
	if port := os.Getenv("TABTV_WEBVIEW_DEBUG_PORT"); port != "" {
		return []string{"--remote-debugging-port=" + port}
	}
	return nil
}

// runtimeJS 在资源服务里补上 `/wails/runtime.js`（v3 的前端运行时，ES 模块）。
// 前端 `plugins/00.host.client.ts` 在宿主里动态 import 它，把 v2 时代的 `window.go` / `window.runtime` 接口垫起来。
func runtimeJS(assets fs.FS) func(http.Handler) http.Handler {
	bundled := application.BundledAssetFileServer(assets)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/wails/runtime.js" {
				bundled.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// chain 依次套上中间件（第一个最外层）。
func chain(ms ...func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		for i := len(ms) - 1; i >= 0; i-- {
			next = ms[i](next)
		}
		return next
	}
}
