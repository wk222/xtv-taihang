package app

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// ServiceStartup 是 Wails v3 的服务启动钩子（v2 的 OnStartup）：app.Run 时按注册顺序调用，
// 窗口在它返回之后才创建 —— 与 v2 一样，启动失败要先落到 failure，前端错误页才读得到。
// ctx 在应用运行期间有效，退出前被取消。
func (a *App) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	a.Startup(ctx)
	return nil
}
