package nativeui

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/axiomdam/axiomdam/desktop/localstore"
)

// versionsTab is the Versions tab: the version history of the asset, with the
// actions that import a new version, make one current and save one out. The
// list follows the inspector's copy of the asset, so it reloads when a version
// is made current.
func (a *App) versionsTab(asset localstore.Asset) ui.Element {
	versions := ui.NewSignalFunc[[]localstore.Version](nil, nil)
	historyErr := ui.NewSignal("")
	loading := ui.NewSignal(true)
	importing := ui.NewSignal(false)
	progress := ui.NewSignal(0.0)
	importErr := ui.NewSignal("")
	actionErr := ui.NewSignal("")
	reload := ui.NewSignal(0)

	ui.Watch(func() string {
		current := a.detail.Get()
		if current == nil {
			return ""
		}
		return current.ID + "|" + current.CurrentVersion.ID + "|" + fmt.Sprint(reload.Get())
	}, func(key, _ string) {
		if key == "" {
			versions.Set(nil)
			loading.Set(false)
			return
		}
		loading.Set(true)
		runAsync(a,
			func() ([]localstore.Version, error) {
				ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
				defer cancel()
				return a.api.Versions(ctx, asset.ID)
			},
			func(history []localstore.Version, err error) {
				if current := a.detail.Peek(); current == nil || current.ID != asset.ID {
					return
				}
				loading.Set(false)
				if err != nil {
					historyErr.Set(err.Error())
					return
				}
				historyErr.Set("")
				versions.Set(history)
			})
	})

	return ui.Column().Style(s.Of(s.Gap(10), s.Padding(0, 0, 10))).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(func() string {
				return plural(len(versions.Get()), "version", "versions")
			}).Style(styleSmallMuted)
			ui.Spacer()
			newVersion := ui.Button("New version…")
			newVersion.Disabled(func() bool { return importing.Get() || a.inspectorAssetTrashed() })
			newVersion.OnClick(func() {
				a.importVersion(asset.ID, importing, progress, importErr)
			})
		})
		ui.Show(func() bool { return importing.Get() }, func() {
			ui.Column().Style(s.Gap(4)).Children(func() {
				ui.ProgressBar(func() float64 { return progress.Get() }).Label("Importing a new version")
				ui.Text(func() string {
					return fmt.Sprintf("Importing… %d%%", int(progress.Get()*100+0.5))
				}).Style(styleSmallMuted)
			})
		})
		errorLine(historyErr)
		errorLine(importErr)
		errorLine(actionErr)
		ui.Show(func() bool { return loading.Get() }, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Spinner()
				ui.Text("Loading versions…").Style(styleMuted)
			})
		})
		ui.Show(func() bool { return !loading.Get() && len(versions.Get()) == 0 }, func() {
			ui.Text("No version history").Style(styleSmallMuted)
		})
		ui.For(versions, func(version localstore.Version) string { return version.ID }, func(version localstore.Version) {
			a.versionRow(asset, version, actionErr)
		})
	})
}

// versionRow is one version of the history: its number, file, date and size,
// whether it is the current one, and the actions on it.
func (a *App) versionRow(asset localstore.Asset, version localstore.Version, failure *ui.Signal[string]) {
	current := func() bool {
		detail := a.detail.Get()
		return detail != nil && detail.CurrentVersion.ID == version.ID
	}
	ui.Column().Style(s.Gap(4)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(fmt.Sprintf("v%d", version.Number)).Style(s.Of(styleBold, s.Width(28), s.NoShrink(true)))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
				ui.Text(version.Filename).Style(s.Of(styleSmall, s.SingleLine(true)))
				ui.Text(formatDate(version.CreatedAt) + " · " + formatBytes(version.Size)).Style(styleCardMeta)
			})
			ui.Show(current, func() {
				ui.Text("Current").Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.Accent)))
			})
		})
		ui.Row().Style(s.Justify(s.End), s.Gap(6)).Children(func() {
			ui.Show(func() bool { return !current() }, func() {
				makeCurrent := ui.Button("Make current")
				makeCurrent.Disabled(func() bool { return a.inspectorAssetTrashed() })
				makeCurrent.OnClick(func() { a.makeCurrent(version.ID, failure) })
			})
			saveAs := ui.Button("Save as…")
			saveAs.OnClick(func() { a.saveVersionAs(version, failure) })
		})
	})
	ui.Divider()
}

// importVersion asks for a file with the system's open panel, imports it as a
// new version of the asset and follows the import with a progress bar. The
// panel and the import run off the main thread; the progress reaches the bar
// through the main thread.
func (a *App) importVersion(assetID string, importing *ui.Signal[bool], progress *ui.Signal[float64], failure *ui.Signal[string]) {
	a.dispatch(func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title:   "Choose a new version",
			Filters: []mygo.FileFilter{{Name: "All files"}},
		})
		if err != nil {
			a.post(func() { failure.Set(err.Error()) })
			return
		}
		if len(paths) == 0 {
			return
		}
		path := paths[0]
		a.post(func() {
			failure.Set("")
			progress.Set(0)
			importing.Set(true)
		})
		ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
		result, importErr := a.api.ImportFile(ctx, path, "", assetID, func(done, total int64) {
			if total <= 0 {
				return
			}
			value := float64(done) / float64(total)
			a.post(func() { progress.Set(min(1, max(0, value))) })
		})
		cancel()
		a.post(func() {
			importing.Set(false)
			if importErr != nil {
				failure.Set(importErr.Error())
				return
			}
			failure.Set("")
			if result.Asset.ID != "" {
				a.applyAsset(&result.Asset)
			}
			a.refresh()
			if result.Duplicate {
				a.notify("That file is already in the version history")
				return
			}
			a.notify("New version imported")
		})
	})
}

// makeCurrent makes a version the current one of the asset.
func (a *App) makeCurrent(versionID string, failure *ui.Signal[string]) {
	detail := a.detail.Peek()
	if detail == nil {
		return
	}
	assetID := detail.ID
	runAsync(a,
		func() (*localstore.Asset, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			updated, err := a.api.MakeCurrent(ctx, assetID, versionID)
			return &updated, err
		},
		func(updated *localstore.Asset, err error) {
			if err != nil {
				failure.Set(err.Error())
				return
			}
			failure.Set("")
			a.applyAsset(updated)
			a.refresh()
			a.notify("Version made current")
		})
}

// saveVersionAs asks where to save a version and copies its original there.
func (a *App) saveVersionAs(version localstore.Version, failure *ui.Signal[string]) {
	a.dispatch(func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Title:       "Save version",
			DefaultPath: filepath.Join(userHome(), version.Filename),
		})
		if err != nil {
			a.post(func() { failure.Set(err.Error()) })
			return
		}
		if path == "" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
		defer cancel()
		reader, err := a.api.OpenOriginal(ctx, version)
		if err != nil {
			a.post(func() { failure.Set(err.Error()) })
			return
		}
		defer reader.Close()
		file, err := os.Create(path)
		if err != nil {
			a.post(func() { failure.Set(err.Error()) })
			return
		}
		_, copyErr := io.Copy(file, reader)
		closeErr := file.Close()
		if copyErr != nil || closeErr != nil {
			a.post(func() { failure.Set("The file could not be saved completely") })
			return
		}
		a.post(func() {
			failure.Set("")
			a.notify("Saved " + filepath.Base(path))
		})
	})
}
