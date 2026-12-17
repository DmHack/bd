package main

import (
	"context"
	"embed"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"

	"netcap-mac/internal/api"
	"netcap-mac/internal/db"
)

//go:embed all:public
var assets embed.FS

//go:embed sql/schema.sql
var schemaSQL string

func main() {
	ctx := context.Background()
	dsn := os.Getenv("NETCAP_DSN")
	if dsn == "" {
		dsn = "postgresql://postgres:postgres@127.0.0.1:5433/telecomm"
	}

	pool, err := db.Connect(ctx, dsn, schemaSQL)
	if err != nil {
		log.Fatalf("Не удалось инициализировать БД: %v", err)
	}
	defer pool.Close()

	apiHandler := api.NewRouter(pool)
	pubFS, _ := fs.Sub(assets, "public")
	fileServer := http.FileServer(http.FS(pubFS))

	// Единый роутер: /api/* -> Go backend, всё остальное -> статика public/
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			apiHandler.ServeHTTP(w, r)
			return
		}
		fileServer.ServeHTTP(w, r)
	})

	err = wails.Run(&options.App{
		Title:  "СПД · оценка пропускной способности",
		Width:  1360,
		Height: 860,
		AssetServer: &assetserver.Options{
			Assets:  assets,
			Handler: handler,
		},
		BackgroundColour: &options.RGBA{R: 15, G: 20, B: 32, A: 255},
		Mac: &mac.Options{
			TitleBar: mac.TitleBarDefault(),
			About: &mac.AboutInfo{
				Title:   "NetCap",
				Message: "Оценка пропускной способности СПД (Go + Gonum Simplex)",
			},
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
