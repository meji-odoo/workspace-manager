//go:build desktop || production || dev || bindings

package main

/*
#cgo linux pkg-config: glib-2.0
#include <glib.h>
*/
import "C"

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
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed packaging/odoo-workspace-manager.png
var icon []byte

func main() {
	// GNOME finds the launcher (and so the icon) from the window's WM_CLASS, which GTK takes from the
	// program name when it starts. Wails sets ProgramName only after creating the window, so set it first.
	C.g_set_prgname(C.CString("odoo-workspace-manager"))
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
		// The window icon replaces the generic one in the dock; the program name matches the launcher's StartupWMClass.
		Linux: &linux.Options{Icon: icon, ProgramName: "odoo-workspace-manager"},
	}); err != nil {
		log.Fatal(err)
	}
}
