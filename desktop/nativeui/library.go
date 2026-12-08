package nativeui

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/axiomdam/axiomdam/desktop/localstore"
)

// results shows the asset list. The grid and the rows stay mounted so their
// scroll and selection survive a switch; the empty, loading and error states
// paint over them.
func (a *App) results() {
	ui.Box().Style(s.Of(styleContent, s.Position(s.Relative), s.Overflow(s.Clip))).Children(func() {
		a.assetGrid()
		a.assetList()
		ui.Show(func() bool { return a.pageErr.Get() != "" }, a.resultsError)
		ui.Show(func() bool {
			return a.pageErr.Get() == "" && a.pageLoading.Get() && len(a.page.Get().Items) == 0
		}, a.resultsLoading)
		ui.Show(func() bool {
			return a.pageErr.Get() == "" && !a.pageLoading.Get() && len(a.page.Get().Items) == 0
		}, a.resultsEmpty)
	})
}

// resultsError covers the list when the page could not load.
func (a *App) resultsError() {
	ui.Column().Style(s.Of(styleEmpty, s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
		s.Background(s.Palette.Background))).Children(func() {
		sizedIcon(iconInfo, 36).Style(s.TextColor(s.Palette.Danger))
		ui.Text("Library unavailable").Style(s.Of(s.FontSize(18), styleBold))
		ui.Text(func() string { return a.pageErr.Get() }).Style(s.Of(styleSmallMuted, s.MaxWidth(520)))
		ui.Button("Retry").OnClick(func() { a.refresh() })
	})
}

// resultsLoading covers the list on its first load.
func (a *App) resultsLoading() {
	ui.Column().Style(s.Of(styleEmpty, s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
		s.Background(s.Palette.Background))).Children(func() {
		ui.Spinner()
		ui.Text("Loading assets…").Style(styleMuted)
	})
}

// resultsEmpty covers the list when the filters match nothing.
func (a *App) resultsEmpty() {
	ui.Column().Style(s.Of(styleEmpty, s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
		s.Background(s.Palette.Background))).Children(func() {
		a.emptyState()
	})
}

// emptyState says why the list is empty, and offers the way out.
func (a *App) emptyState() {
	ui.Column().Style(styleEmpty).Children(func() {
		sizedIcon(iconAll, 40).Style(s.TextColor(s.Palette.TextMuted))
		ui.Text(func() string { return a.emptyMessage() }).Style(styleMuted)
		ui.Show(a.filtersOn, func() {
			ui.Button("Clear filters").OnClick(func() { a.clearFilters() })
		}, func() {
			ui.Show(func() bool { return a.section.Get() == "all" }, func() {
				ui.PrimaryButton("Import assets").OnClick(func() { a.openImport(nil) })
			})
		})
	})
}

// emptyMessage says why the list is empty, reading the signals as a binding.
func (a *App) emptyMessage() string {
	switch {
	case a.filtersOn():
		return "No assets match these filters"
	case a.section.Get() == "trash":
		return "The trash is empty"
	case a.section.Get() == "favorites":
		return "No favorites yet"
	case a.section.Get() == "shared":
		return "No shared assets"
	case a.activeCollection() != nil:
		return "This collection is empty"
	default:
		return "Your library is empty: import your first assets"
	}
}

// assetGrid shows the assets as cards with their thumbnails.
func (a *App) assetGrid() {
	ui.GridView(func() []localstore.Asset { return a.page.Get().Items },
		func(asset localstore.Asset) string { return asset.ID },
		func(asset localstore.Asset, row ui.ListRow) {
			a.assetCard(asset, row)
		}).CellSize(196, 252).SelectMany(a.chosen).
		OnActivate(func(asset localstore.Asset) { a.openAsset(asset.ID) }).
		ItemLabel(func(asset localstore.Asset) string { return assetTitle(asset.Title, asset.CurrentVersion.Filename) }).
		Label("Assets").Hidden(func() bool { return a.layout.Get() != "grid" }).
		Style(s.Of(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0), s.Gap(12), s.Padding(0, 0, 8)))
}

// assetCard is one card of the grid.
func (a *App) assetCard(asset localstore.Asset, row ui.ListRow) {
	chosen := func() bool { return a.chosen.Has(asset.ID) }
	ui.Column().Style(s.Of(styleCard, s.Gap(6), s.Width(s.Fill), s.Height(s.Fill), s.Dynamic(func() s.Attr {
		if chosen() {
			return s.Of(s.BorderWidth(2), s.BorderColor(s.Palette.Accent))
		}
		return s.Of(s.BorderWidth(1), s.BorderColor(s.Palette.Border))
	}))).
		ContextMenu(func(menu *ui.Menu) { a.assetMenu(menu, asset) }).
		Children(func() {
			ui.Box().Style(styleThumbBox).Children(func() {
				sizedIcon(kindIcon(asset.CurrentVersion.Kind), 34).Style(s.TextColor(s.Palette.TextMuted))
				ui.Box().Style(s.Of(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0))).Children(func() {
					ui.Image(func() ui.ImageSource { return a.thumbnailSource(asset) }).Fit(ui.Cover).
						Style(s.Width(s.Fill), s.Height(s.Fill))
				})
			})
			ui.Text(assetTitle(asset.Title, asset.CurrentVersion.Filename)).Style(styleCardTitle)
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text(extension(asset.CurrentVersion.Filename)).Style(styleCardMeta)
				ui.Text("·").Style(styleCardMeta)
				ui.Text(formatBytes(asset.CurrentVersion.Size)).Style(styleCardMeta)
				ui.Show(func() bool { return asset.CurrentVersion.Number > 1 }, func() {
					ui.Text("·").Style(styleCardMeta)
					ui.Text(func() string { return fmt.Sprintf("v%d", asset.CurrentVersion.Number) }).Style(styleCardMeta)
				})
				ui.Spacer()
				ui.Show(func() bool { return chosen() }, func() {
					sizedIcon(iconCheck, 13).Style(s.TextColor(s.Palette.Accent))
				})
			})
		})
}

// assetList shows the assets as rows with thumbnails, sizes and dates.
func (a *App) assetList() {
	ui.List(func() []localstore.Asset { return a.page.Get().Items },
		func(asset localstore.Asset) string { return asset.ID },
		func(asset localstore.Asset, row ui.ListRow) {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).
				ContextMenu(func(menu *ui.Menu) { a.assetMenu(menu, asset) }).
				Children(func() {
					ui.Box().Style(s.Of(s.Width(40), s.Height(40), s.Radius(6), s.Overflow(s.Clip),
						s.Background(s.Palette.SurfaceHover), s.Align(s.Center), s.Justify(s.Center))).Children(func() {
						sizedIcon(kindIcon(asset.CurrentVersion.Kind), 20).Style(s.TextColor(s.Palette.TextMuted))
						ui.Image(func() ui.ImageSource { return a.thumbnailSource(asset) }).Fit(ui.Cover).
							Style(s.Width(s.Fill), s.Height(s.Fill))
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
						ui.Text(assetTitle(asset.Title, asset.CurrentVersion.Filename)).Style(styleCardTitle)
						ui.Text(asset.CurrentVersion.Filename).Style(styleCardMeta)
					})
					ui.Text(extension(asset.CurrentVersion.Filename)).Style(s.Of(styleCardMeta, s.Width(70)))
					ui.Text(formatBytes(asset.CurrentVersion.Size)).Style(s.Of(styleCardMeta, s.Width(80)))
					ui.Text(formatDate(asset.CreatedAt)).Style(s.Of(styleCardMeta, s.Width(110)))
					ui.Show(func() bool { return a.chosen.Has(asset.ID) }, func() {
						sizedIcon(iconCheck, 15).Style(s.TextColor(s.Palette.Accent))
					})
				})
		}).RowHeight(52).SelectMany(a.chosen).
		RowStyle(s.Of(s.Direction(s.Horizontal), s.Padding(4, 8), s.Align(s.Center))).
		OnActivate(func(asset localstore.Asset) { a.openAsset(asset.ID) }).
		RowLabel(func(asset localstore.Asset) string { return assetTitle(asset.Title, asset.CurrentVersion.Filename) }).
		Label("Assets").Hidden(func() bool { return a.layout.Get() != "list" }).
		Style(s.Of(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0)))
}

// assetMenu builds the context menu of an asset card or row.
func (a *App) assetMenu(menu *ui.Menu, asset localstore.Asset) {
	menu.Item("Open details").OnClick(func() { a.openAsset(asset.ID) })
	label := "Add to favorites"
	if asset.Favorite {
		label = "Remove from favorites"
	}
	menu.Item(label).OnClick(func() { a.favoriteAsset(asset) })
	menu.Item("Download original…").OnClick(func() { a.saveAsset(asset) })
	if a.section.Peek() == "trash" {
		menu.Item("Restore").OnClick(func() { a.restoreAsset(asset) })
	} else {
		menu.Item("Add to collection…").OnClick(func() { a.addToCollection([]string{asset.ID}) })
		menu.Separator()
		menu.Item("Move to trash").Danger().OnClick(func() { a.trashAsset(asset) })
	}
}

// pagination is the pager under the list.
func (a *App) pagination() {
	ui.Show(func() bool { return a.page.Get().Total > 0 }, func() {
		ui.Row().Style(stylePager).Children(func() {
			ui.Text(func() string {
				page := a.page.Get()
				last := min(page.Offset+len(page.Items), page.Total)
				return fmt.Sprintf("Showing %d–%d of %d", page.Offset+1, last, page.Total)
			}).Style(styleSmallMuted)
			ui.Spacer()
			ui.Button("").Label("Previous page").Tooltip("Previous page").
				Disabled(func() bool { return a.offset.Get() == 0 }).Style(styleToolbarButton).
				OnClick(func() { a.offset.Set(max(0, a.offset.Peek()-pageSize)) }).
				Children(func() { sizedIcon(iconChevronLeft, 16) })
			ui.Text(func() string {
				return fmt.Sprintf("%d / %d", a.offset.Get()/pageSize+1,
					pageCount(a.page.Get().Total, pageSize))
			}).Style(styleMono)
			ui.Button("").Label("Next page").Tooltip("Next page").
				Disabled(func() bool { return a.offset.Get()+pageSize >= a.page.Get().Total }).
				Style(styleToolbarButton).
				OnClick(func() { a.offset.Set(a.offset.Peek() + pageSize) }).
				Children(func() { sizedIcon(iconChevronRight, 16) })
		})
	})
}

// --- asset actions --------------------------------------------------------

// metadataOf copies the editable metadata of an asset.
func metadataOf(asset localstore.Asset) localstore.Metadata {
	return localstore.Metadata{
		Title:       asset.Title,
		Description: asset.Description,
		Tags:        append([]string(nil), asset.Tags...),
		Fields:      maps.Clone(asset.Fields),
		Favorite:    asset.Favorite,
	}
}

// favoriteAsset adds an asset to the favorites or takes it out.
func (a *App) favoriteAsset(asset localstore.Asset) {
	metadata := metadataOf(asset)
	metadata.Favorite = !asset.Favorite
	runAsync(a,
		func() (*localstore.Asset, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			updated, err := a.api.UpdateAsset(ctx, asset.ID, metadata)
			return &updated, err
		},
		func(updated *localstore.Asset, err error) {
			if err != nil {
				a.notifyError(err.Error())
				return
			}
			a.applyAsset(updated)
			a.refresh()
		})
}

// trashAsset asks, then moves an asset to the trash.
func (a *App) trashAsset(asset localstore.Asset) {
	a.ask("Move asset to trash?",
		"All shared links for this asset will be revoked. The original and its version history are kept.",
		"Move to trash", "Asset moved to trash", true,
		func(ctx context.Context) error { return a.api.TrashAsset(ctx, asset.ID) })
}

// restoreAsset restores an asset from the trash.
func (a *App) restoreAsset(asset localstore.Asset) {
	runAsync(a,
		func() (*localstore.Asset, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			restored, err := a.api.RestoreAsset(ctx, asset.ID)
			return &restored, err
		},
		func(restored *localstore.Asset, err error) {
			if err != nil {
				a.notifyError(err.Error())
				return
			}
			a.applyAsset(restored)
			a.refresh()
			a.notify("Asset restored")
		})
}

// saveAsset asks where to save an original, then copies it there.
func (a *App) saveAsset(asset localstore.Asset) {
	version := asset.CurrentVersion
	a.dispatch(func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Title:       "Save original",
			DefaultPath: filepath.Join(userHome(), version.Filename),
		})
		if err != nil {
			a.post(func() { a.notifyError(err.Error()) })
			return
		}
		if path == "" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
		defer cancel()
		reader, err := a.api.OpenOriginal(ctx, version)
		if err != nil {
			a.post(func() { a.notifyError(err.Error()) })
			return
		}
		defer reader.Close()
		file, err := os.Create(path)
		if err != nil {
			a.post(func() { a.notifyError(err.Error()) })
			return
		}
		_, copyErr := io.Copy(file, reader)
		closeErr := file.Close()
		if copyErr != nil || closeErr != nil {
			a.post(func() { a.notifyError("The file could not be saved completely") })
			return
		}
		a.post(func() { a.notify("Saved " + filepath.Base(path)) })
	})
}

// userHome returns the home directory, or the current one.
func userHome() string {
	if home, err := os.UserHomeDir(); err == nil {
		return home
	}
	return "."
}

// assetDate returns when an asset was imported, for the list's date column.
func assetDate(asset localstore.Asset) time.Time { return asset.CreatedAt }
