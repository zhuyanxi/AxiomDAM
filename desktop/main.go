package main

import (
	"log"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/axiomdam/axiomdam/desktop/nativeui"
)

// AxiomDAM's desktop shell is built with MyGo in native UI mode: MyGo draws
// the window itself from Go, with no HTML, no JavaScript, no frontend build
// and no webview. Windows show the workbench of package nativeui and call the
// local SQLite catalog, the Perkeep blob store and the cloud sync manager
// directly through the adapter in native_bridge.go, so image, audio and video
// previews read the blobs in-process and nothing listens on the loopback.
func main() {
	mygo.App.SetName("AxiomDAM")
	mygo.App.SetVersion(desktopVersion)

	if !mygo.App.RequestSingleInstanceLock() {
		return // The running instance takes over.
	}

	service := &DesktopService{}
	if os.Getenv("MYGO_GENERATE") == "" {
		initialized, err := NewDesktopService()
		if err != nil {
			log.Fatal(err)
		}
		service = initialized
	}

	application := nativeui.NewApp(newDesktopAPI(service))
	service.setWorkspaceListener(application.WorkspaceChanged)
	mygo.App.SetMenu(desktopMenu(application))

	mygo.App.OnSecondInstance(func(args []string, workingDir string) {
		if windows := mygo.Windows(); len(windows) > 0 {
			windows[0].Restore()
			windows[0].Focus()
		}
	})

	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:           "AxiomDAM",
			Width:           1440,
			Height:          900,
			MinWidth:        960,
			MinHeight:       640,
			StateKey:        "main",
			BackgroundColor: "light-dark(#f6f7f9, #0f1115)",
			Content:         ui.View(application.View),
		})
	})

	runErr := mygo.App.Run()
	if err := service.shutdown(); err != nil {
		log.Printf("Could not close the local catalog cleanly: %v", err)
	}
	if runErr != nil {
		log.Printf("AxiomDAM exited: %v", runErr)
	}
}
