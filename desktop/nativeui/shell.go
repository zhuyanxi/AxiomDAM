package nativeui

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// topBar is the window's header: the breadcrumb, the search field and the
// import button.
func (a *App) topBar() {
	ui.Row().Style(styleTopBar).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text("Library").Style(styleSmallMuted)
			ui.Text("›").Style(styleSmallMuted)
			ui.Text(a.pageTitle).Style(s.Of(styleSmall, styleBold))
		})
		ui.Spacer()
		search := ui.SearchField(a.search).Placeholder("Search your library").Label("Search assets").
			Style(s.Width(300), s.Radius(8))
		a.searchFocus = func() { search.Focus() }
		ui.PrimaryButton("Upload files").OnClick(func() { a.openImport(nil) })
	})
}

// sidebar is the library navigation: sections, file kinds, collections,
// tags, and the storage footer.
func (a *App) sidebar() {
	ui.Column().Style(styleSidebar).Hidden(func() bool { return !a.sidebarShown() }).Children(func() {
		ui.Column().Style(styleSidebarHead).Children(func() {
			ui.Row().Style(s.Gap(0), s.Align(s.Center)).Children(func() {
				ui.Text("Axiom").Style(styleBrand)
				ui.Text("DAM").Style(s.Of(styleBrand, s.TextColor(s.Palette.Accent)))
			})
			ui.Text("A private local library").Style(styleSidebarSub)
		})
		ui.Column().Style(s.Padding(0, 12, 10)).Children(func() {
			ui.Row().Style(styleWorkspace).Children(func() {
				ui.Box().Style(styleAvatar).Children(func() {
					ui.Text("P").Style(styleAvatarText)
				})
				ui.Column().Style(s.Gap(0)).Children(func() {
					ui.Text("Personal library").Style(s.Of(styleSmall, styleBold, s.SingleLine(true)))
					ui.Text("Private workspace").Style(styleSmallMuted)
				})
			})
		})
		ui.Sidebar(a.nav, func() {
			ui.SidebarSection("Library", nil, func() {
				for _, option := range Sections {
					section := option
					item := ui.SidebarItem(section.ID, sectionIcon(section.ID), section.Label)
					item.Children(func() {
						ui.Badge(func() string { return fmt.Sprint(a.sectionCount(section.ID)) })
					})
				}
			})
			ui.SidebarSection("File types", nil, func() {
				for _, option := range Kinds {
					kind := option
					item := ui.SidebarItem("kind:"+kind.ID, kindIcon(kind.ID), kind.Label)
					item.Children(func() {
						ui.Badge(func() string { return fmt.Sprint(a.library.Get().Kinds[kind.ID]) })
					})
				}
			})
			ui.SidebarSection("Workspaces", nil, func() {
				ui.SidebarItem("workspace:new", iconPlus, "New workspace")
				ui.Dynamic(func() {
					for _, target := range a.workspaces.Get() {
						value := target
						item := ui.SidebarItem("workspace:"+value.ID, iconFolderOpen, value.Name)
						count := a.workspaceCollectionCount(value.CollectionID)
						item.Children(func() {
							ui.Badge(fmt.Sprint(count))
						})
					}
				})
			})
			ui.SidebarSection("Collections", nil, func() {
				ui.SidebarItem("collection:new", iconPlus, "New collection")
				ui.Dynamic(func() {
					collections := a.library.Get().Collections
					for _, collection := range collections {
						if a.workspaceOwnsCollection(collection.ID) {
							continue
						}
						value := collection
						item := ui.SidebarItem("collection:"+value.ID, iconFolder, value.Name)
						item.Children(func() {
							ui.Badge(func() string { return fmt.Sprint(value.Count) })
						})
					}
				})
			})
			ui.Dynamic(func() {
				tags := a.library.Get().Tags
				if len(tags) == 0 {
					return
				}
				ui.SidebarSection("Tags", nil, func() {
					limit := min(len(tags), 8)
					for _, tag := range tags[:limit] {
						value := tag
						item := ui.SidebarItem("tag:"+value.Name, iconTag, value.Name)
						item.Children(func() {
							ui.Badge(func() string { return fmt.Sprint(value.Count) })
						})
					}
				})
			})
		}).Label("Library navigation").Style(styleSidebarNav)
		ui.Column().Style(styleSidebarFoot).Children(func() {
			ui.Row().Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8)).Children(func() {
				sizedIcon(iconSettings, 16).Style(s.TextColor(s.Palette.TextMuted))
				ui.Column().Style(s.Gap(0), s.Grow(1)).Children(func() {
					ui.Text(func() string {
						library := a.library.Get()
						return formatBytes(library.OriginalBytes)
					}).Style(s.Of(styleSmall, styleBold))
					ui.Text(func() string {
						return plural(a.library.Get().VersionCount, "original", "originals")
					}).Style(styleSmallMuted)
				})
				ui.Button("").Label("Library settings").Tooltip("Library settings").Style(styleToolbarButton).
					OnClick(func() { a.settingsOpen.Set(true) }).Children(func() {
					sizedIcon(iconSettings, 16)
				})
			})
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Box().Style(s.Of(s.Width(7), s.Height(7), s.Radius(4), s.Background(func() s.Color {
					if a.libraryErr.Get() != "" {
						return s.Palette.Danger
					}
					return s.Palette.Success
				})))
				ui.Text(func() string {
					if a.libraryErr.Get() != "" {
						return "Connection interrupted"
					}
					return "Private library"
				}).Style(styleSmallMuted)
				ui.Spacer()
				ui.Text(func() string { return "v" + a.library.Get().Session.Version }).Style(styleMono)
			})
		})
	})
}

// sectionCount is the sidebar's count for a library section.
func (a *App) sectionCount(section string) int {
	library := a.library.Peek()
	switch section {
	case "favorites":
		return library.FavoriteCount
	case "shared":
		return library.SharedCount
	case "trash":
		return library.TrashCount
	default:
		return library.AssetCount
	}
}

// heading is the page's title block: what the list shows, how much of it,
// and the collection's own actions.
func (a *App) heading() {
	ui.Row().Style(styleHeading).Children(func() {
		ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text("CREATIVE WORKSPACE").Style(s.Of(styleEyebrow, s.NoWrap(true)))
			ui.Text(a.pageTitle).Style(styleTitle)
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					return plural(a.page.Get().Total, "asset", "assets")
				}).Style(styleSmall)
				ui.Text("·").Style(styleSmallMuted)
				ui.Text(func() string {
					if a.section.Peek() == "trash" {
						return "Originals retained"
					}
					return formatBytes(a.library.Peek().OriginalBytes) + " in library"
				}).Style(styleSmallMuted)
			})
		})
		ui.Show(func() bool { return a.activeCollection() != nil }, func() {
			ui.Button("").Label("Delete collection").Tooltip("Delete collection").Style(styleToolbarButton).
				OnClick(func() { a.deleteActiveCollection() }).Children(func() {
				sizedIcon(iconTrash, 17)
			})
		})
		ui.Button("").Label("Refresh").Tooltip("Refresh").Style(styleToolbarButton).OnClick(func() {
			a.refresh()
		}).Children(func() {
			sizedIcon(iconRefresh, 16)
		})
	})
}

// banners shows the failures and the storage warnings above the list.
func (a *App) banners() {
	ui.Show(func() bool { return a.libraryErr.Get() != "" }, func() {
		ui.Row().Style(s.Of(styleBannerError, s.Margin(0, 20, 6))).Children(func() {
			sizedIcon(iconInfo, 15).Style(s.TextColor(s.Palette.Danger))
			ui.Text(func() string { return a.libraryErr.Get() }).Style(s.Of(styleSmall, s.Grow(1)))
			ui.Button("Retry").Style(styleToolbarButton).OnClick(func() { a.refresh() })
		})
	})
	ui.Show(func() bool { return a.storageErr.Get() != "" }, func() {
		ui.Row().Style(s.Of(styleBannerWarn, s.Margin(0, 20, 6))).Children(func() {
			sizedIcon(iconInfo, 15).Style(s.TextColor(s.Palette.Warning))
			ui.Text(func() string { return "Storage status unavailable: " + a.storageErr.Get() }).Style(styleSmall)
		})
	})
	ui.Show(func() bool {
		storage := a.library.Get().Storage
		return storage.State != "" && storage.State != "ok"
	}, func() {
		ui.Row().Style(s.Of(styleBannerWarn, s.Margin(0, 20, 6))).Children(func() {
			sizedIcon(iconInfo, 15).Style(s.TextColor(s.Palette.Warning))
			ui.Text(func() string {
				storage := a.library.Get().Storage
				message := fmt.Sprintf("%s: %s available, %s used.", strings.ToUpper(storage.State),
					formatBytes(int64(storage.AvailableBytes)), formatPercent(storage.UsedPercent))
				if storage.State == "critical" {
					message += " New uploads are paused."
				}
				return message
			}).Style(styleSmall).Style(s.Grow(1))
		})
	})
}

// statusBar is the footer: what the library holds, and that it is local.
func (a *App) statusBar() {
	ui.Row().Style(styleStatusBar).Children(func() {
		ui.Text(func() string { return plural(a.library.Get().AssetCount, "asset", "assets") }).Style(styleSmallMuted)
		ui.Text("·").Style(styleSmallMuted)
		ui.Text(func() string { return plural(a.library.Get().VersionCount, "original", "originals") }).Style(styleSmallMuted)
		ui.Text("·").Style(styleSmallMuted)
		ui.Text(func() string { return formatBytes(a.library.Get().OriginalBytes) + " stored" }).Style(styleSmallMuted)
		ui.Show(func() bool { return a.chosen.Len() > 0 }, func() {
			ui.Text("·").Style(styleSmallMuted)
			ui.Text(func() string { return plural(a.chosen.Len(), "asset selected", "assets selected") }).Style(styleSmallMuted)
		})
		ui.Spacer()
		ui.Text(func() string {
			if a.section.Get() == "trash" {
				return "Originals are kept in the trash"
			}
			return "Stored only on this computer"
		}).Style(styleSmallMuted)
	})
}

// sidebarShown reports whether the window is wide enough for the sidebar.
func (a *App) sidebarShown() bool {
	return a.ctx.Size().Get().Width >= 860
}
