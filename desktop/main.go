package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Wails uses Go's `embed` package to embed the frontend files into the binary.
// Any files in the frontend/dist folder will be embedded into the binary and
// made available to the frontend.
// See https://pkg.go.dev/embed for more information.

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	service, err := NewDesktopService()
	if err != nil {
		log.Fatal(err)
	}
	app := application.New(application.Options{
		Name:        "AxiomDAM",
		Description: "A private local creative asset library",
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "com.axiomdam.desktop",
		},
		Services: []application.Service{
			application.NewService(service),
		},
		Assets: application.AssetOptions{
			Handler: newDesktopAssetHandler(service, application.AssetFileServerFS(assets)),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  "AxiomDAM",
		Width:  1440,
		Height: 900,
		URL:    "/",
	})
	if err := app.Run(); err != nil {
		log.Printf("AxiomDAM exited: %v", err)
	}
	if err := service.shutdown(); err != nil {
		log.Printf("Could not close the local catalog cleanly: %v", err)
	}
}
