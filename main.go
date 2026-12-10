package main

import (
	"embed"
	"log"
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"

	"norvale-launcher/internal/launcher"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	dataDir, err := launcher.DefaultDataDir()
	if err != nil {
		log.Fatal(err)
	}
	if override := os.Getenv("NORVALE_LAUNCHER_DATA_DIR"); override != "" {
		dataDir = override
	}

	launcherService, err := launcher.NewService(dataDir)
	if err != nil {
		log.Fatal(err)
	}

	app := application.New(application.Options{
		Name:        launcher.AppName,
		Description: "Simple, offline-first Minecraft: Java Edition launcher",
		Services: []application.Service{
			application.NewService(launcherService),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	launcherService.SetEmitter(func(name string, data any) {
		app.Event.Emit(name, data)
	})

	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:         launcher.AppName,
		Width:         1280,
		Height:        720,
		MinWidth:      1280,
		MinHeight:     720,
		MaxWidth:      1280,
		MaxHeight:     720,
		DisableResize: true,
		URL:           "/",
	})

	app.OnShutdown(func() {
		launcherService.Shutdown()
	})

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
