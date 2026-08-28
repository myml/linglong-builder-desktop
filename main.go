package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	// 创建应用：v3 将「应用创建 / 服务注册 / 窗口创建 / 执行」分离。
	// App 作为 service 注册，绑定到前端生成的服务绑定。
	app := application.New(application.Options{
		Name:        "Linglong 工程构建器",
		Description: "基于如意玲珑（linglong）的图形化工程构建工具",
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	// 注册 App 服务（依赖注入 application 实例，供对话框 / 事件使用）
	app.RegisterService(application.NewService(NewApp(app)))

	// 创建主窗口
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "Linglong 工程构建器",
		Width:            1200,
		Height:           860,
		MinWidth:         900,
		MinHeight:        700,
		BackgroundColour: application.NewRGB(27, 38, 54),
		URL:              "/",
	})

	// 运行应用（阻塞直到退出）
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
