//go:build desktop || production || dev || bindings

package main

import (
	"context"
	"embed"
	"log"
	"os"
	"path/filepath"

	"odoo-workspace-manager/internal/manager"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	config, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	var appContext context.Context
	m, err := manager.Open(filepath.Join(config, "odoo-workspace-manager"), func(event string, data any) {
		if appContext != nil {
			runtime.EventsEmit(appContext, event, data)
		}
	})
	if err != nil {
		log.Fatal(err)
	}
	if err = wails.Run(&options.App{
		Title: "Odoo Workspace Manager", Width: 1380, Height: 900, MinWidth: 820, MinHeight: 600,
		BackgroundColour: options.NewRGB(20, 24, 32),
		AssetServer:      &assetserver.Options{Assets: assets},
		OnStartup:        func(ctx context.Context) { appContext = ctx },
		OnShutdown:       func(context.Context) { m.Shutdown() },
		Bind:             []interface{}{m},
	}); err != nil {
		log.Fatal(err)
	}
}
