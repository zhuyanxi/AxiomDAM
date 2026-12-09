package nativeui

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/axiomdam/axiomdam/desktop/workspace"
)

const (
	// maxWorkspaceName is the longest workspace name the sheet lets through;
	// the manager takes 1 to 100 characters.
	maxWorkspaceName = 100
	// workspacePollInterval is how often the settings tab re-reads the
	// workspaces while it shows, so a scan's progress and counters follow
	// without a manual refresh.
	workspacePollInterval = 2 * time.Second
)

// styleWorkspaceCard is the look of one workspace in the settings tab.
var styleWorkspaceCard = s.Of(s.Direction(s.Vertical), s.Gap(6), s.Padding(12, 14),
	s.Radius(8), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border))

// watchWorkspaces loads the workspace list when the view mounts, reloads it
// whenever a background scan reports a change, and polls it while the settings
// tab shows it so scan progress follows.
func (a *App) watchWorkspaces() {
	ui.Watch(a.workspaceRevision.Get, func(_, _ int) { a.loadWorkspaces() })
	// The settings tab is polled while it shows, and stops as the sheet or the
	// tab goes: a timer left over checks before polling again.
	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	var arm func()
	arm = func() {
		stop()
		if !a.settingsOpen.Peek() || a.settingsTab.Peek() != "workspaces" {
			return
		}
		cancel = a.ctx.After(workspacePollInterval, func() {
			cancel = nil
			if !a.settingsOpen.Peek() || a.settingsTab.Peek() != "workspaces" {
				return
			}
			a.loadWorkspaces()
			arm()
		})
	}
	ui.Watch(func() bool {
		return a.settingsOpen.Get() && a.settingsTab.Get() == "workspaces"
	}, func(active, _ bool) {
		if active {
			a.loadWorkspaces()
			arm()
		} else {
			stop()
		}
	})
	ui.OnCleanup(stop)
}

// loadWorkspaces reads the workspaces and publishes them to the window.
func (a *App) loadWorkspaces() {
	// The spinner shows while the first answer is on its way; later polls and
	// background reloads are quiet.
	if a.workspaces.Peek() == nil {
		a.workspacesLoading.Set(true)
	}
	runAsync(a,
		func() ([]workspace.Workspace, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			return a.api.ListWorkspaces(ctx)
		},
		func(list []workspace.Workspace, err error) {
			a.workspacesLoading.Set(false)
			if err != nil {
				a.workspacesErr.Set(err.Error())
				return
			}
			a.workspacesErr.Set("")
			if list == nil {
				list = []workspace.Workspace{}
			}
			if a.workspaces.Peek() != nil && slices.Equal(a.workspaces.Peek(), list) {
				return
			}
			a.workspaces.Set(list)
		})
}

// replaceWorkspace puts one workspace's new state in the list, so an action's
// answer shows before the next poll.
func (a *App) replaceWorkspace(updated workspace.Workspace) {
	list := append([]workspace.Workspace(nil), a.workspaces.Peek()...)
	for index := range list {
		if list[index].ID == updated.ID {
			list[index] = updated
		}
	}
	a.workspaces.Set(list)
}

// workspaceDialog is the sheet that binds a local directory to the library.
// Its state lives on the App, so the menu and the sidebar open the same sheet,
// and so the folder picker, which runs off the main thread, can fill it in.
func (a *App) workspaceDialog() {
	ui.Dialog(a.workspaceDialogOpen, func(panel ui.Element) {
		panel.Label("New workspace")
		panel.Style(s.Of(s.Width(520), s.MaxWidth(s.Percent(94)), s.Padding(24), s.Gap(12)))
		dialogTitle("New workspace")
		ui.Text("Bind a folder to the library: AxiomDAM imports the files it finds, turns edits into new versions, and only marks files that disappear as missing.").Style(styleMuted)

		fieldColumn("Name", func() {
			input := ui.TextInput(a.workspaceName).Placeholder("Shoots").
				MaxLength(maxWorkspaceName).OnSubmit(func() { a.createWorkspace() })
			input.Label("Workspace name")
			input.Disabled(func() bool { return a.workspaceBusy.Get() })
			input.Focus()
		})
		fieldColumn("Folder", func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Box().Style(s.Of(s.Grow(1), s.MinWidth(0), styleSettingsPath)).Children(func() {
					ui.Text(func() string {
						if path := a.workspacePath.Get(); path != "" {
							return path
						}
						return "No folder chosen"
					}).Style(s.Of(styleMono, s.SingleLine(true)))
				})
				ui.Button("Choose folder…").Disabled(func() bool { return a.workspaceBusy.Get() }).
					OnClick(func() { a.chooseWorkspaceFolder() })
			})
			ui.Text("The folder must be an absolute path; AxiomDAM may not watch its own data directory.").Style(styleSmallMuted)
		})
		errorLine(a.workspaceErr)
		dialogButtons(func() {
			ui.Button("Cancel").Disabled(func() bool { return a.workspaceBusy.Get() }).OnClick(func() {
				a.workspaceDialogOpen.Set(false)
			})
			ui.PrimaryButton(func() string {
				if a.workspaceBusy.Get() {
					return "Creating…"
				}
				return "Create workspace"
			}).Disabled(func() bool {
				if a.workspaceBusy.Get() {
					return true
				}
				return strings.TrimSpace(a.workspaceName.Get()) == "" ||
					strings.TrimSpace(a.workspacePath.Get()) == ""
			}).OnClick(func() { a.createWorkspace() })
		})
	})
}

// AddWorkspace opens the new-workspace sheet, for the menu and the sidebar.
func (a *App) AddWorkspace() {
	a.workspaceName.Set("")
	a.workspacePath.Set("")
	a.workspaceErr.Set("")
	a.workspaceBusy.Set(false)
	a.workspaceDialogOpen.Set(true)
}

// chooseWorkspaceFolder asks for a directory with the system's panel and puts
// it in the sheet, naming the workspace after it when no name was typed yet.
func (a *App) chooseWorkspaceFolder() {
	if a.workspaceBusy.Peek() {
		return
	}
	a.dispatch(func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title:     "Choose a folder to watch",
			Directory: true,
		})
		if err != nil {
			a.post(func() { a.workspaceErr.Set(err.Error()) })
			return
		}
		if len(paths) == 0 {
			return
		}
		a.post(func() {
			path := paths[0]
			a.workspacePath.Set(path)
			if strings.TrimSpace(a.workspaceName.Peek()) == "" {
				a.workspaceName.Set(filepath.Base(path))
			}
			a.workspaceErr.Set("")
		})
	})
}

// createWorkspace binds the folder the sheet holds to the library.
func (a *App) createWorkspace() {
	name := strings.TrimSpace(a.workspaceName.Peek())
	path := strings.TrimSpace(a.workspacePath.Peek())
	if name == "" {
		a.workspaceErr.Set("Enter a name for the workspace.")
		return
	}
	if path == "" {
		a.workspaceErr.Set("Choose the folder to watch.")
		return
	}
	if a.workspaceBusy.Peek() {
		return
	}
	a.workspaceBusy.Set(true)
	a.workspaceErr.Set("")
	runAsync(a,
		func() (workspace.Workspace, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			return a.api.CreateWorkspace(ctx, name, path)
		},
		func(created workspace.Workspace, err error) {
			a.workspaceBusy.Set(false)
			if err != nil {
				a.workspaceErr.Set(err.Error())
				return
			}
			a.workspaceDialogOpen.Set(false)
			a.loadWorkspaces()
			a.refresh()
			if created.CollectionID != "" {
				a.showCollection(created.CollectionID)
			}
			a.notify("Workspace created; indexing started")
		})
}

// settingsWorkspaces is the settings tab that lists the workspaces, with their
// state, counts and actions.
func (a *App) settingsWorkspaces() {
	ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
		ui.Text("Workspaces").Style(styleSettingsPaneTitle)
		ui.Spacer()
		ui.PrimaryButton("+ Add workspace").OnClick(func() { a.AddWorkspace() })
	})
	ui.Text("Bind local folders to the library: AxiomDAM imports the files it finds, turns edits into new versions, and only marks files that disappear as missing.").Style(styleSmallMuted)
	errorLine(a.workspacesErr)
	ui.Show(func() bool { return a.workspacesLoading.Get() }, func() {
		settingsLoading("Reading the workspaces…")
	})
	ui.Show(func() bool {
		return !a.workspacesLoading.Get() && a.workspaces.Get() != nil && len(a.workspaces.Get()) == 0
	}, func() {
		ui.Column().Style(s.Gap(8), s.Padding(18), s.Radius(8),
			s.Background(s.Palette.Surface), s.Align(s.Center)).Children(func() {
			sizedIcon(iconFolderOpen, 28).Style(s.TextColor(s.Palette.TextMuted))
			ui.Text("No workspaces yet").Style(s.Of(s.FontSize(14), styleBold))
			ui.Text("Choose a folder to watch: the files already in it are imported, new files are added, and edited files become new versions.").Style(styleSmallMuted)
			ui.PrimaryButton("+ Add workspace").OnClick(func() { a.AddWorkspace() })
		})
	})
	ui.Dynamic(func() {
		for _, target := range a.workspaces.Get() {
			a.workspaceCard(target)
		}
	})
	ui.Text("Files that disappear from a workspace are marked missing, never trashed. Removing a workspace stops watching its folder and keeps the collection and the assets already imported.").Style(styleSmallMuted)
}

// workspaceCard shows one workspace: its name, folder, state, counts and
// actions. It is made inside a Dynamic, so it is remade as the list changes.
func (a *App) workspaceCard(target workspace.Workspace) {
	ui.Column().Style(styleWorkspaceCard).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			sizedIcon(iconFolderOpen, 16).Style(s.TextColor(s.Palette.TextMuted))
			ui.Text(target.Name).Style(s.Of(styleBold, s.Grow(1), s.MinWidth(0), s.SingleLine(true)))
			ui.Text(workspaceStateLabel(target)).Style(s.Of(styleSmallMuted, s.FontWeight(s.Bold)))
		})
		ui.Text(target.Path).Style(s.Of(styleMono, styleSmallMuted, s.SingleLine(true)))
		ui.Text(workspaceStatusText(target)).Style(styleSmall)
		if target.Phase == "importing" && target.ImportTotal > 0 {
			ui.ProgressBar(float64(target.ImportDone)/float64(target.ImportTotal)).
				Style(s.Height(6), s.Radius(3)).Label("Import progress")
			ui.Text(fmt.Sprintf("%s of %s imported", formatBytes(target.ImportDone),
				formatBytes(target.ImportTotal))).Style(styleSmallMuted)
		}
		ui.Text(workspaceCountsText(target)).Style(styleSmallMuted)
		if target.LastError != "" {
			ui.Text("Last error: " + target.LastError).Style(s.Of(styleSmall, s.TextColor(s.Palette.Danger)))
		}
		if !target.LastScanAt.IsZero() {
			ui.Text("Last scan " + formatDate(target.LastScanAt)).Style(styleSmallMuted)
		}
		if target.LastEvent != "" {
			ui.Text(target.LastEvent).Style(styleSmallMuted)
		}
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
			ui.Button("Open folder").OnClick(func() { a.openWorkspaceFolder(target) })
			ui.Button("Rescan").OnClick(func() { a.rescanWorkspace(target) })
			if target.Paused {
				ui.Button("Resume").OnClick(func() { a.setWorkspacePaused(target, false) })
			} else {
				ui.Button("Pause").OnClick(func() { a.setWorkspacePaused(target, true) })
			}
			ui.Spacer()
			ui.Button("Remove").Style(s.Of(s.TextColor(s.Palette.Danger))).
				OnClick(func() { a.confirmRemoveWorkspace(target) })
		})
	})
}

// workspaceStateLabel names what a workspace's watcher is doing, for the card.
func workspaceStateLabel(target workspace.Workspace) string {
	if target.Paused {
		return "Paused"
	}
	switch target.Phase {
	case "scanning":
		return "Scanning"
	case "importing":
		return "Importing"
	case "error":
		return "Error"
	default:
		return "Watching"
	}
}

// workspaceStatusText says what the watcher is doing in a sentence.
func workspaceStatusText(target workspace.Workspace) string {
	if target.Paused {
		return "Paused: the folder is not checked until it resumes."
	}
	switch target.Phase {
	case "scanning":
		return "Scanning the folder for changes…"
	case "importing":
		path := target.Importing
		if path == "" {
			return "Importing files…"
		}
		return "Importing " + path + "…"
	case "error":
		return "The last scan failed; AxiomDAM retries in a moment."
	default:
		return "Watching for changes."
	}
}

// workspaceCountsText summarizes what a workspace tracks.
func workspaceCountsText(target workspace.Workspace) string {
	return fmt.Sprintf("%s · %s · %s",
		plural(target.Files, "file", "files"),
		plural(target.Missing, "missing file", "missing files"),
		plural(target.Versions, "version", "versions"))
}

// openWorkspaceFolder opens a workspace's directory in the system's file
// manager.
func (a *App) openWorkspaceFolder(target workspace.Workspace) {
	runAsync(a,
		func() (struct{}, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			return struct{}{}, a.api.OpenWorkspaceFolder(ctx, target.ID)
		},
		func(_ struct{}, err error) {
			if err != nil {
				a.notifyError(err.Error())
				return
			}
			a.notify("Opened " + target.Name)
		})
}

// rescanWorkspace asks for an immediate rescan of a workspace.
func (a *App) rescanWorkspace(target workspace.Workspace) {
	runAsync(a,
		func() (struct{}, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			return struct{}{}, a.api.ScanWorkspace(ctx, target.ID)
		},
		func(_ struct{}, err error) {
			if err != nil {
				a.notifyError(err.Error())
				return
			}
			a.notify("Rescan started")
			a.loadWorkspaces()
		})
}

// setWorkspacePaused pauses or resumes a workspace's watcher.
func (a *App) setWorkspacePaused(target workspace.Workspace, paused bool) {
	runAsync(a,
		func() (workspace.Workspace, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			return a.api.SetWorkspacePaused(ctx, target.ID, paused)
		},
		func(updated workspace.Workspace, err error) {
			if err != nil {
				a.notifyError(err.Error())
				return
			}
			a.replaceWorkspace(updated)
			if paused {
				a.notify(target.Name + " paused")
			} else {
				a.notify(target.Name + " resumed")
			}
		})
}

// confirmRemoveWorkspace asks, then stops watching a workspace. Its collection
// and the assets already imported stay in the library.
func (a *App) confirmRemoveWorkspace(target workspace.Workspace) {
	a.ask("Remove workspace?",
		fmt.Sprintf("Stop watching %q. Its collection and the assets already imported stay in the library.", target.Path),
		"Remove workspace", "Workspace removed", true,
		func(ctx context.Context) error {
			if err := a.api.RemoveWorkspace(ctx, target.ID); err != nil {
				return err
			}
			a.post(func() {
				a.workspaceRevision.Update(func(value int) int { return value + 1 })
			})
			return nil
		})
}

// workspaceCollectionCount is the number of assets the library holds for a
// workspace, read from the library summary so the sidebar badge follows it.
func (a *App) workspaceCollectionCount(collectionID string) int {
	if collectionID == "" {
		return 0
	}
	for _, collection := range a.library.Get().Collections {
		if collection.ID == collectionID {
			return collection.Count
		}
	}
	return 0
}

// workspaceOwnsCollection reports whether a library collection holds a
// workspace's files: the sidebar shows those in the Workspaces section, not
// again under Collections.
func (a *App) workspaceOwnsCollection(collectionID string) bool {
	for _, target := range a.workspaces.Get() {
		if target.CollectionID == collectionID {
			return true
		}
	}
	return false
}
