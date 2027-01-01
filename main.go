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
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"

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

// App holds the window-level actions that the manager cannot do itself.
type App struct {
	ctx     context.Context
	restart bool
}

// Restart closes the app (stopping its servers and terminals as on any exit) and starts it again,
// so an installed update takes effect.
func (a *App) Restart() {
	a.restart = true
	runtime.Quit(a.ctx)
}

func main() {
	// GNOME finds the launcher (and so the icon) from the window's WM_CLASS, which GTK takes from the
	// program name when it starts. Wails sets ProgramName only after creating the window, so set it first.
	C.g_set_prgname(C.CString("odoo-workspace-manager"))
	config, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	app := &App{}
	m, err := manager.Open(filepath.Join(config, "odoo-workspace-manager"), func(event string, data any) {
		if app.ctx != nil {
			runtime.EventsEmit(app.ctx, event, data)
		}
	})
	if err != nil {
		log.Fatal(err)
	}
	if err = wails.Run(&options.App{
		Title: "Odoo Workspace Manager", Width: 1380, Height: 900, MinWidth: 820, MinHeight: 600,
		BackgroundColour: options.NewRGB(20, 24, 32),
		AssetServer:      &assetserver.Options{Assets: assets, Handler: reviewFiles(m)},
		OnStartup:        func(ctx context.Context) { app.ctx = ctx },
		OnShutdown:       func(context.Context) { m.Shutdown() },
		Bind:             []interface{}{m, app},
		// The window icon replaces the generic one in the dock; the program name matches the launcher's StartupWMClass.
		Linux: &linux.Options{Icon: icon, ProgramName: "odoo-workspace-manager"},
	}); err != nil {
		log.Fatal(err)
	}
	if app.restart {
		// The manager has released its lock on shutdown; os.Executable already names the updated file.
		exe, err := os.Executable()
		if err == nil {
			err = syscall.Exec(exe, os.Args, os.Environ())
		}
		log.Fatal(err)
	}
}

// reviewFiles serves the pictures and videos of a self review at /review-file/<workspace>/<name>,
// with range requests so videos can be played and seeked.
func reviewFiles(m *manager.Manager) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest, ok := strings.CutPrefix(r.URL.Path, "/review-file/")
		id, name, found := strings.Cut(rest, "/")
		if !ok || !found || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
			http.NotFound(w, r)
			return
		}
		file, err := m.ReviewFile(id, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFile(w, r, file)
	})
}
