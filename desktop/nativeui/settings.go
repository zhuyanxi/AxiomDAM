package nativeui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/axiomdam/axiomdam/desktop/cloudsync"
)

// cloudPollInterval is how often the cloud sync status is read while the
// settings sheet shows the cloud sync tab.
const cloudPollInterval = 5 * time.Second

// settingsTabs are the sections of the settings sheet.
var settingsTabs = []struct{ ID, Label string }{
	{ID: "metadata", Label: "Metadata"},
	{ID: "storage", Label: "Local storage"},
	{ID: "workspaces", Label: "Workspaces"},
	{ID: "cloud", Label: "Cloud sync"},
}

var (
	styleSettingsTitle     = s.Of(s.FontSize(18), s.FontWeight(s.Bold))
	styleSettingsPaneTitle = s.Of(s.FontSize(16), s.FontWeight(s.Bold))
	styleSettingsPath      = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8),
		s.Padding(6, 10), s.Radius(6), s.Background(s.Palette.Surface), s.BorderWidth(1),
		s.BorderColor(s.Palette.Border))
	styleSettingsStatus = s.Of(s.Direction(s.Vertical), s.Gap(4), s.Padding(10, 12),
		s.Radius(8), s.Background(s.Palette.SurfaceHover))
)

// settingsDrafts is the state the sheet's forms edit while it shows. The
// drafts are made each time the sheet opens, from what is saved.
type settingsDrafts struct {
	storage *settingsStorageDraft
	cloud   *settingsCloudDraft
}

// settingsStorageDraft is the local storage form's state while the sheet is
// open.
type settingsStorageDraft struct {
	target *ui.Signal[string]
	busy   *ui.Signal[bool]
}

// newSettingsStorageDraft makes the local storage form, seeded with the
// directory the library lives in now.
func newSettingsStorageDraft(location *StorageLocation) *settingsStorageDraft {
	target := ""
	if location != nil {
		target = location.Directory
	}
	return &settingsStorageDraft{
		target: ui.NewSignal(target),
		busy:   ui.NewSignal(false),
	}
}

// settingsCloudDraft is the cloud sync form's state while the sheet is open.
type settingsCloudDraft struct {
	enabled  *ui.Signal[bool]
	bucket   *ui.Signal[string]
	region   *ui.Signal[string]
	endpoint *ui.Signal[string]
	prefix   *ui.Signal[string]
	profile  *ui.Signal[string]
	autoSync *ui.Signal[bool]
	busy     *ui.Signal[bool]
}

// newSettingsCloudDraft makes the cloud sync form, seeded from the saved
// settings when they are already loaded.
func newSettingsCloudDraft(settings *cloudsync.Settings) *settingsCloudDraft {
	values := cloudsync.Settings{Prefix: "axiomdam"}
	if settings != nil {
		values = *settings
		if values.Prefix == "" {
			values.Prefix = "axiomdam"
		}
	}
	return &settingsCloudDraft{
		enabled:  ui.NewSignal(values.Enabled),
		bucket:   ui.NewSignal(values.Bucket),
		region:   ui.NewSignal(values.Region),
		endpoint: ui.NewSignal(values.Endpoint),
		prefix:   ui.NewSignal(values.Prefix),
		profile:  ui.NewSignal(values.Profile),
		autoSync: ui.NewSignal(values.AutoSync),
		busy:     ui.NewSignal(false),
	}
}

// seed fills the form from the saved settings; it runs in a Watch's apply,
// as the settings arrive after the sheet opened.
func (drafts *settingsCloudDraft) seed(settings *cloudsync.Settings) {
	if settings == nil {
		return
	}
	drafts.enabled.Set(settings.Enabled)
	drafts.bucket.Set(settings.Bucket)
	drafts.region.Set(settings.Region)
	drafts.endpoint.Set(settings.Endpoint)
	drafts.prefix.Set(settings.Prefix)
	drafts.profile.Set(settings.Profile)
	drafts.autoSync.Set(settings.AutoSync)
}

// settings returns the values the form holds.
func (drafts *settingsCloudDraft) settings() cloudsync.Settings {
	return cloudsync.Settings{
		Enabled:  drafts.enabled.Peek(),
		Bucket:   drafts.bucket.Peek(),
		Region:   drafts.region.Peek(),
		Endpoint: drafts.endpoint.Peek(),
		Prefix:   drafts.prefix.Peek(),
		Profile:  drafts.profile.Peek(),
		AutoSync: drafts.autoSync.Peek(),
	}
}

// settingsSheet is the library settings: the metadata summary, the local
// storage location and the AWS cloud sync settings.
func (a *App) settingsSheet() {
	a.watchSettings()
	ui.Dialog(a.settingsOpen, func(panel ui.Element) {
		panel.Label("Settings")
		panel.Style(s.Of(s.Width(760), s.MaxWidth(s.Percent(94)), s.Height(640),
			s.MaxHeight(s.Percent(92)), s.Padding(0), s.Gap(0), s.Direction(s.Vertical)))

		drafts := &settingsDrafts{
			storage: newSettingsStorageDraft(a.storageLocation.Peek()),
			cloud:   newSettingsCloudDraft(a.cloudSettings.Peek()),
		}
		a.seedSettingsDrafts(drafts)

		a.settingsHeader()
		ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
			a.settingsTabColumn()
			ui.ScrollView().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
				ui.Column().Style(s.Padding(20), s.Gap(14), s.MinWidth(0)).Children(func() {
					ui.Show(func() bool { return a.settingsTab.Get() == "metadata" }, a.settingsMetadata)
					ui.Show(func() bool { return a.settingsTab.Get() == "storage" }, func() {
						a.settingsStorage(drafts.storage)
					})
					ui.Show(func() bool { return a.settingsTab.Get() == "workspaces" }, a.settingsWorkspaces)
					ui.Show(func() bool { return a.settingsTab.Get() == "cloud" }, func() {
						a.settingsCloud(drafts.cloud)
					})
				})
			})
		})
		ui.Row().Style(styleDialogFooter).Children(func() {
			ui.PrimaryButton("Done").OnClick(func() { a.settingsOpen.Set(false) })
		})
	})
}

// settingsHeader is the sheet's top bar: its title and the close button.
func (a *App) settingsHeader() {
	ui.Row().Style(s.Padding(16, 20), s.Align(s.Center), s.Gap(10),
		s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(s.Palette.Border)).Children(func() {
		sizedIcon(iconSettings, 18).Style(s.TextColor(s.Palette.TextMuted))
		ui.Text("Settings").Style(styleSettingsTitle)
		ui.Spacer()
		ui.Button("").Label("Close settings").Tooltip("Close").Style(styleToolbarButton).
			OnClick(func() { a.settingsOpen.Set(false) }).Children(func() {
			sizedIcon(iconX, 16)
		})
	})
}

// settingsTabColumn is the sheet's tab list, the active tab filled in the
// accent.
func (a *App) settingsTabColumn() {
	ui.Column().Style(s.Width(190), s.NoShrink(true), s.Padding(10), s.Gap(4),
		s.Background(s.Palette.Surface), s.BorderWidth(s.Pad(0, 0, 0, 1)),
		s.BorderColor(s.Palette.Border)).Children(func() {
		for _, option := range settingsTabs {
			tab := option
			active := func() bool { return a.settingsTab.Get() == tab.ID }
			ui.Button(tab.Label).Style(s.Of(
				s.Width(s.Fill), s.Justify(s.Start), s.Radius(8),
				s.Background(func() s.Color {
					if active() {
						return s.Palette.Accent
					}
					return s.Palette.Surface
				}),
				s.BorderColor(func() s.Color {
					if active() {
						return s.Palette.Accent
					}
					return s.Palette.Surface
				}),
				s.TextColor(func() s.Color {
					if active() {
						return s.Palette.AccentText
					}
					return s.Palette.Text
				}),
			)).OnClick(func() { a.settingsTab.Set(tab.ID) })
		}
	})
}

// seedSettingsDrafts keeps the forms in step with the saved data as it
// arrives after the sheet opened.
func (a *App) seedSettingsDrafts(drafts *settingsDrafts) {
	ui.Watch(a.storageLocation.Get, func(location *StorageLocation, _ *StorageLocation) {
		if location != nil && drafts.storage.target.Peek() == "" {
			drafts.storage.target.Set(location.Directory)
		}
	})
	ui.Watch(a.cloudSettings.Get, func(settings *cloudsync.Settings, _ *cloudsync.Settings) {
		if settings != nil {
			drafts.cloud.seed(settings)
		}
	})
}

// settingsMetadata is the metadata summary tab.
func (a *App) settingsMetadata() {
	ui.Text("Library").Style(styleSettingsPaneTitle)
	ui.Text("This library is private: the catalog and the originals stay on this computer.").Style(styleSmallMuted)
	ui.Divider()
	rows := []struct {
		label string
		value func() string
	}{
		{"Version", func() string { return a.library.Get().Session.Version }},
		{"Library ID", func() string { return a.library.Get().Session.LibraryID }},
		{"Assets", func() string { return fmt.Sprint(a.library.Get().AssetCount) }},
		{"Originals", func() string { return fmt.Sprint(a.library.Get().VersionCount) }},
		{"Original size", func() string { return formatBytes(a.library.Get().OriginalBytes) }},
		{"Upload limit", func() string { return formatBytes(a.library.Get().Session.MaxUploadBytes) }},
		{"Disk available", func() string {
			return formatBytes(int64(a.library.Get().Storage.AvailableBytes))
		}},
		{"Disk usage", func() string { return formatPercent(a.library.Get().Storage.UsedPercent) }},
		{"Storage status", func() string {
			state := a.library.Get().Storage.State
			if state == "" {
				return "Unknown"
			}
			return strings.ToUpper(state)
		}},
	}
	ui.Column().Style(s.Gap(6)).Children(func() {
		for _, row := range rows {
			r := row
			ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
				ui.Text(r.label).Style(styleSmallMuted)
				ui.Spacer()
				ui.Text(r.value).Style(styleMono)
			})
		}
	})
	ui.Divider()
	ui.Text("Export").Style(styleSettingsPaneTitle)
	ui.Text("Write every asset's metadata to a JSON-lines file you choose.").Style(styleSmallMuted)
	ui.Row().Style(s.Gap(8)).Children(func() {
		ui.Button("Export metadata…").OnClick(func() { a.exportMetadata() })
	})
}

// settingsStorage is the local storage tab: where the library lives, the
// current folder, and moving it somewhere else.
func (a *App) settingsStorage(draft *settingsStorageDraft) {
	environmentManaged := func() bool {
		location := a.storageLocation.Get()
		return location != nil && location.EnvironmentManaged
	}
	ui.Text("Local storage").Style(styleSettingsPaneTitle)
	ui.Text("Your catalog and original files are stored together in this directory.").Style(styleSmallMuted)
	errorLine(a.storageSheetErr)
	noticeLine(a.storageNotice)
	ui.Show(func() bool {
		return a.storageLoading.Get() && a.storageLocation.Get() == nil
	}, func() { settingsLoading("Reading the storage location…") })
	ui.Show(func() bool { return a.storageLocation.Get() != nil }, func() {
		ui.Column().Style(styleFormField).Children(func() {
			ui.Text("Storage directory").Style(styleFieldLabel)
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Box().Style(s.Of(s.Grow(1), s.MinWidth(0), styleSettingsPath)).Children(func() {
					ui.Text(func() string {
						location := a.storageLocation.Get()
						if location == nil {
							return ""
						}
						return location.Directory
					}).Style(s.Of(styleMono, s.SingleLine(true)))
				})
				ui.Button("Copy path").OnClick(func() {
					location := a.storageLocation.Peek()
					if location == nil || a.ctx == nil {
						return
					}
					a.ctx.WriteClipboard(location.Directory)
					a.notify("Storage directory copied")
				})
			})
			ui.Text(func() string {
				location := a.storageLocation.Get()
				if location == nil {
					return ""
				}
				return "Default directory: " + location.DefaultDirectory
			}).Style(styleSmallMuted)
		})
		ui.Show(environmentManaged, func() {
			ui.Text("This directory is controlled by AXIOMDAM_DESKTOP_DATA_DIR and cannot be changed in Settings.").Style(styleSmallMuted)
		})
		ui.Column().Style(styleFormField).Children(func() {
			ui.Text("New storage directory").Style(styleFieldLabel)
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				field := ui.TextInput(draft.target).Placeholder("/path/to/a/new/library").
					Label("New storage directory").Style(s.Grow(1))
				field.Disabled(func() bool { return draft.busy.Get() || environmentManaged() })
				ui.Button("Choose…").Disabled(func() bool {
					return draft.busy.Get() || environmentManaged()
				}).OnClick(func() { a.chooseStorageDirectory(draft) })
			})
			ui.Text("Changing the directory copies the catalog and all the original files, verifies them, and keeps the current directory as a backup. The destination must be empty.").Style(styleSmallMuted)
		})
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
			open := ui.Button(func() string {
				if draft.busy.Get() {
					return "Working…"
				}
				return "Open current folder"
			})
			open.Disabled(func() bool { return draft.busy.Get() }).
				OnClick(func() { a.openStorageDirectory(draft) })
			move := ui.PrimaryButton("Move data and use this location")
			move.Disabled(func() bool {
				if draft.busy.Get() || environmentManaged() {
					return true
				}
				target := strings.TrimSpace(draft.target.Get())
				if target == "" {
					return true
				}
				location := a.storageLocation.Get()
				return location != nil && target == location.Directory
			}).OnClick(func() { a.moveStorage(draft) })
		})
	})
}

// settingsCloud is the AWS sync tab: the saved settings, the status and the
// sync actions.
func (a *App) settingsCloud(draft *settingsCloudDraft) {
	ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Text("Cloud sync").Style(styleSettingsPaneTitle)
		ui.Text(func() string {
			status := a.cloudStatus.Get()
			if status != nil && status.Enabled {
				return "Enabled"
			}
			return "Off"
		}).Style(s.Of(styleSmallMuted, s.FontWeight(s.Bold)))
		ui.Show(func() bool { return cloudSyncing(a.cloudStatus.Get()) }, func() { ui.Spinner() })
	})
	ui.Text("Sync this local library with a private S3 bucket. Use the AWS credential chain or a named profile; access keys are never stored here.").Style(styleSmallMuted)
	errorLine(a.cloudSheetErr)
	noticeLine(a.cloudNotice)
	ui.Show(func() bool {
		return a.cloudLoading.Get() && a.cloudSettings.Get() == nil
	}, func() { settingsLoading("Reading the cloud sync settings…") })

	ui.Checkbox(draft.enabled, "Enable S3 sync").Disabled(func() bool { return draft.busy.Get() })
	ui.Box().Style(s.Columns(s.Repeat(2, s.Fr(1))), s.GapX(14), s.GapY(10)).Children(func() {
		fieldColumn("S3 bucket", func() {
			ui.TextInput(draft.bucket).Placeholder("my-private-assets").Label("S3 bucket").
				Disabled(func() bool { return draft.busy.Get() })
		})
		fieldColumn("S3 signing region", func() {
			ui.TextInput(draft.region).Placeholder("us-west-2 or auto").Label("S3 signing region").
				Disabled(func() bool { return draft.busy.Get() })
		})
		fieldColumn("Object prefix", func() {
			ui.TextInput(draft.prefix).Placeholder("axiomdam").Label("Object prefix").
				Disabled(func() bool { return draft.busy.Get() })
		})
		fieldColumn("AWS profile (optional)", func() {
			ui.TextInput(draft.profile).Placeholder("default").Label("AWS profile").
				Disabled(func() bool { return draft.busy.Get() })
		})
		fieldColumn("S3-compatible endpoint (optional)", func() {
			ui.TextInput(draft.endpoint).Placeholder("https://<account>.r2.cloudflarestorage.com").Label("S3-compatible endpoint").
				Disabled(func() bool { return draft.busy.Get() })
		})
	})
	ui.Text("Leave blank for AWS S3. Compatible endpoints use path-style requests; HTTP is allowed only for localhost MinIO.").Style(styleSmallMuted)
	ui.Checkbox(draft.autoSync, "Automatically sync while AxiomDAM is open").Disabled(func() bool {
		return draft.busy.Get() || !draft.enabled.Get()
	})
	ui.Text("Auto sync checks every 45 seconds. Simultaneous edits on multiple computers pause with a conflict instead of overwriting either catalog.").Style(styleSmallMuted)

	a.settingsCloudStatus()
	a.settingsCloudActions(draft)

	ui.Text("Sync requires S3 List/Get/Put permissions. Configure encryption on the bucket; the app does not delete remote generations or blobs. Back up the bucket and local library independently.").Style(styleSmallMuted)
}

// settingsCloudStatus shows the phase, the failures and the last sync.
func (a *App) settingsCloudStatus() {
	ui.Column().Style(styleSettingsStatus).Children(func() {
		ui.Text(func() string { return cloudStatusText(a.cloudStatus.Get()) }).Style(styleSmall)
		ui.Show(func() bool {
			status := a.cloudStatus.Get()
			return status != nil && status.Message != "" && !status.Conflict
		}, func() {
			ui.Text(func() string {
				status := a.cloudStatus.Get()
				if status == nil {
					return ""
				}
				return status.Message
			}).Style(styleSmallMuted)
		})
		ui.Show(func() bool {
			status := a.cloudStatus.Get()
			return status != nil && status.LastError != ""
		}, func() {
			ui.Text(func() string {
				status := a.cloudStatus.Get()
				if status == nil {
					return ""
				}
				return "Last error: " + status.LastError
			}).Style(s.Of(styleSmall, s.TextColor(s.Palette.Danger)))
		})
		ui.Show(func() bool {
			status := a.cloudStatus.Get()
			return status != nil && status.Conflict
		}, func() {
			ui.Text("Another computer published changes. Upload this computer or download the cloud copy to resolve it; neither is overwritten automatically.").Style(s.Of(styleSmall, s.TextColor(s.Palette.Warning)))
		})
		ui.Show(func() bool {
			status := a.cloudStatus.Get()
			return status != nil && status.LastSyncAt.Year() > 1
		}, func() {
			ui.Text(func() string {
				status := a.cloudStatus.Get()
				if status == nil {
					return ""
				}
				return fmt.Sprintf("Last sync %s · %s uploaded · %s downloaded",
					formatDate(status.LastSyncAt),
					plural(status.UploadBlobs, "blob", "blobs"),
					plural(status.DownloadBlobs, "blob", "blobs"))
			}).Style(styleSmallMuted)
		})
	})
}

// settingsCloudActions is the row of cloud sync buttons.
func (a *App) settingsCloudActions(draft *settingsCloudDraft) {
	disabled := func() bool { return draft.busy.Get() || !draft.enabled.Get() }
	ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
		ui.Show(func() bool { return draft.busy.Get() || a.cloudLoading.Get() }, func() { ui.Spinner() })
		test := ui.Button("Test connection")
		test.Disabled(disabled).OnClick(func() { a.testCloudConnection(draft) })
		save := ui.PrimaryButton("Save settings")
		save.Disabled(disabled).OnClick(func() { a.saveCloudSettings(draft) })
		sync := ui.Button(func() string {
			if draft.busy.Get() {
				return "Working…"
			}
			return "Sync now"
		})
		sync.Disabled(disabled).OnClick(func() { a.syncCloudNow(draft) })
		upload := ui.Button("Upload this computer")
		upload.Disabled(disabled).OnClick(func() { a.confirmCloudSync(draft, "upload") })
		download := ui.Button("Download cloud copy")
		download.Disabled(disabled).OnClick(func() { a.confirmCloudSync(draft, "download") })
	})
}

// settingsLoading shows a spinner and a message in a pane that is loading.
func settingsLoading(message string) {
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Spinner()
		ui.Text(message).Style(styleMuted)
	})
}

// watchSettings loads the sheet's data when it opens, and polls the cloud
// status while the cloud sync tab shows.
func (a *App) watchSettings() {
	ui.Watch(a.settingsOpen.Get, func(open, _ bool) {
		if !open {
			return
		}
		a.storageSheetErr.Set("")
		a.storageNotice.Set("")
		a.cloudSheetErr.Set("")
		a.cloudNotice.Set("")
		a.loadStorageLocation()
		a.loadCloudSettings()
	})
	// The status is polled while the sheet shows the cloud tab, and stops
	// as the sheet closes: a timer left over checks before polling again.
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
		if !a.settingsOpen.Peek() || a.settingsTab.Peek() != "cloud" {
			return
		}
		cancel = a.ctx.After(cloudPollInterval, func() {
			cancel = nil
			if !a.settingsOpen.Peek() || a.settingsTab.Peek() != "cloud" {
				return
			}
			a.loadCloudStatus()
			arm()
		})
	}
	ui.Watch(func() bool { return a.settingsOpen.Get() && a.settingsTab.Get() == "cloud" },
		func(active, _ bool) {
			if active {
				a.loadCloudStatus()
				arm()
			} else {
				stop()
			}
		})
	ui.OnCleanup(stop)
}

// loadStorageLocation loads the local storage facts when the sheet opens.
func (a *App) loadStorageLocation() {
	if a.storageLocation.Peek() != nil || a.storageLoading.Peek() {
		return
	}
	a.storageLoading.Set(true)
	runAsync(a,
		func() (*StorageLocation, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			location, err := a.api.StorageLocation(ctx)
			if err != nil {
				return nil, err
			}
			return &location, nil
		},
		func(location *StorageLocation, err error) {
			a.storageLoading.Set(false)
			if err != nil {
				a.storageSheetErr.Set(err.Error())
				return
			}
			a.storageSheetErr.Set("")
			a.storageLocation.Set(location)
		})
}

// cloudLoad is the cloud settings and status read together as the sheet
// opens.
type cloudLoad struct {
	settings cloudsync.Settings
	status   cloudsync.Status
}

// loadCloudSettings loads the saved cloud settings and the sync status when
// the sheet opens.
func (a *App) loadCloudSettings() {
	if a.cloudSettings.Peek() != nil || a.cloudLoading.Peek() {
		return
	}
	a.cloudLoading.Set(true)
	runAsync(a,
		func() (cloudLoad, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			settings, err := a.api.CloudSettings(ctx)
			if err != nil {
				return cloudLoad{}, err
			}
			status, err := a.api.CloudStatus(ctx)
			if err != nil {
				return cloudLoad{}, err
			}
			return cloudLoad{settings: settings, status: status}, nil
		},
		func(load cloudLoad, err error) {
			a.cloudLoading.Set(false)
			if err != nil {
				a.cloudSheetErr.Set(err.Error())
				return
			}
			a.cloudSheetErr.Set("")
			settings, status := load.settings, load.status
			a.cloudSettings.Set(&settings)
			a.cloudStatus.Set(&status)
		})
}

// loadCloudStatus reads the cloud sync state again.
func (a *App) loadCloudStatus() {
	if a.cloudLoading.Peek() {
		return
	}
	a.cloudLoading.Set(true)
	runAsync(a,
		func() (cloudsync.Status, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			return a.api.CloudStatus(ctx)
		},
		func(status cloudsync.Status, err error) {
			a.cloudLoading.Set(false)
			if err != nil {
				a.cloudSheetErr.Set(err.Error())
				return
			}
			a.cloudStatus.Set(&status)
		})
}

// cloudStatusText says what the cloud sync is doing, for the status block.
func cloudStatusText(status *cloudsync.Status) string {
	if status == nil {
		return "Cloud sync is off."
	}
	if status.Conflict {
		return "Sync paused: the cloud copy and this library both changed."
	}
	switch status.Phase {
	case "", "idle":
		if status.Enabled {
			return "Cloud sync is on and idle."
		}
		return "Cloud sync is off."
	case "connecting":
		return "Connecting to the S3 bucket…"
	case "uploading":
		return "Uploading this library's catalog…"
	case "downloading":
		return "Downloading the cloud catalog…"
	case "error":
		return "The last sync failed."
	default:
		return "Cloud sync is " + status.Phase + "."
	}
}

// cloudSyncing reports whether a sync is on its way.
func cloudSyncing(status *cloudsync.Status) bool {
	if status == nil {
		return false
	}
	switch status.Phase {
	case "connecting", "uploading", "downloading":
		return true
	}
	return false
}

// cloudSyncResultText is the notice shown after a sync ran.
func cloudSyncResultText(status cloudsync.Status) string {
	if status.Message != "" {
		return status.Message
	}
	if status.Phase == "idle" {
		return "Cloud sync finished"
	}
	return "Cloud sync: " + status.Phase
}

// saveCloudSettings saves the cloud sync form on this computer.
func (a *App) saveCloudSettings(draft *settingsCloudDraft) {
	if draft.busy.Peek() {
		return
	}
	settings := draft.settings()
	draft.busy.Set(true)
	a.cloudSheetErr.Set("")
	a.cloudNotice.Set("")
	runAsync(a,
		func() (cloudsync.Settings, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			return settings, a.api.SaveCloudSettings(ctx, settings)
		},
		func(saved cloudsync.Settings, err error) {
			draft.busy.Set(false)
			if err != nil {
				a.cloudSheetErr.Set(err.Error())
				return
			}
			a.cloudSettings.Set(&saved)
			a.cloudNotice.Set("Cloud sync settings saved on this computer")
			a.loadCloudStatus()
		})
}

// testCloudConnection saves the form, then verifies the S3 bucket.
func (a *App) testCloudConnection(draft *settingsCloudDraft) {
	if draft.busy.Peek() {
		return
	}
	settings := draft.settings()
	draft.busy.Set(true)
	a.cloudSheetErr.Set("")
	a.cloudNotice.Set("")
	runAsync(a,
		func() (struct{}, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			if err := a.api.SaveCloudSettings(ctx, settings); err != nil {
				return struct{}{}, err
			}
			return struct{}{}, a.api.TestCloud(ctx)
		},
		func(_ struct{}, err error) {
			draft.busy.Set(false)
			if err != nil {
				a.cloudSheetErr.Set(err.Error())
				return
			}
			a.cloudSettings.Set(&settings)
			a.cloudNotice.Set("S3 bucket connection verified")
			a.loadCloudStatus()
		})
}

// syncCloudNow saves the form, then runs the automatic sync.
func (a *App) syncCloudNow(draft *settingsCloudDraft) {
	if draft.busy.Peek() {
		return
	}
	settings := draft.settings()
	draft.busy.Set(true)
	a.cloudSheetErr.Set("")
	a.cloudNotice.Set("")
	runAsync(a,
		func() (cloudsync.Status, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			if err := a.api.SaveCloudSettings(ctx, settings); err != nil {
				return cloudsync.Status{}, err
			}
			return a.api.RunCloudSync(ctx, "auto")
		},
		func(status cloudsync.Status, err error) {
			draft.busy.Set(false)
			if err != nil {
				a.cloudSheetErr.Set(err.Error())
				a.loadCloudStatus()
				return
			}
			a.cloudSettings.Set(&settings)
			a.cloudStatus.Set(&status)
			a.cloudNotice.Set(cloudSyncResultText(status))
		})
}

// confirmCloudSync asks, then uploads this catalog or replaces it from the
// cloud.
func (a *App) confirmCloudSync(draft *settingsCloudDraft, mode string) {
	if draft.busy.Peek() {
		return
	}
	settings := draft.settings()
	title, message, action, success := "", "", "", ""
	destructive := false
	switch mode {
	case "upload":
		title = "Upload this catalog to S3?"
		message = "Publish this computer's catalog as the latest cloud generation. If another device has published changes, the upload stops with a conflict."
		action = "Upload catalog"
		success = "Catalog uploaded"
	default:
		title = "Replace this catalog from S3?"
		message = "Download the latest cloud catalog and replace this computer's local catalog. A local recovery snapshot is kept before the replacement."
		action = "Download and replace"
		success = "Catalog downloaded"
		destructive = true
	}
	a.ask(title, message, action, success, destructive, func(ctx context.Context) error {
		if err := a.api.SaveCloudSettings(ctx, settings); err != nil {
			return err
		}
		status, err := a.api.RunCloudSync(ctx, mode)
		if err != nil {
			return err
		}
		a.post(func() {
			a.cloudSettings.Set(&settings)
			a.cloudStatus.Set(&status)
			a.cloudNotice.Set(cloudSyncResultText(status))
		})
		return nil
	})
}

// openStorageDirectory opens the current library directory in the system's
// file manager.
func (a *App) openStorageDirectory(draft *settingsStorageDraft) {
	if draft.busy.Peek() {
		return
	}
	draft.busy.Set(true)
	a.storageSheetErr.Set("")
	a.storageNotice.Set("")
	runAsync(a,
		func() (struct{}, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			return struct{}{}, a.api.OpenStorageDirectory(ctx)
		},
		func(_ struct{}, err error) {
			draft.busy.Set(false)
			if err != nil {
				a.storageSheetErr.Set(err.Error())
				return
			}
			a.storageNotice.Set("Opened the current storage directory")
		})
}

// chooseStorageDirectory asks for a directory with the system's panel and
// puts it in the form.
func (a *App) chooseStorageDirectory(draft *settingsStorageDraft) {
	if draft.busy.Peek() {
		return
	}
	a.dispatch(func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title:             "Choose the storage directory",
			Directory:         true,
			CreateDirectories: true,
		})
		if err != nil {
			a.post(func() { a.storageSheetErr.Set(err.Error()) })
			return
		}
		if len(paths) == 0 {
			return
		}
		a.post(func() {
			draft.target.Set(paths[0])
			a.storageSheetErr.Set("")
		})
	})
}

// moveStorage asks, then copies the library to the chosen directory and
// switches to it, keeping the old directory as a backup.
func (a *App) moveStorage(draft *settingsStorageDraft) {
	target := strings.TrimSpace(draft.target.Peek())
	location := a.storageLocation.Peek()
	if target == "" || (location != nil && target == location.Directory) {
		return
	}
	message := fmt.Sprintf("AxiomDAM will copy the catalog and the original files to %q, verify that it can reopen them, then use that directory. The destination must be empty, and the current directory stays as a backup.", target)
	success := "Storage moved"
	if location != nil && location.Directory != "" {
		success = "Storage moved; the previous copy remains at " + location.Directory
	}
	a.ask("Move library?", message, "Copy and switch", success, false, func(ctx context.Context) error {
		moved, err := a.api.MigrateStorage(ctx, target)
		if err != nil {
			return err
		}
		a.post(func() {
			a.storageLocation.Set(&moved)
			draft.target.Set(moved.Directory)
			switch {
			case moved.PreviousDirectory != "":
				a.storageNotice.Set(fmt.Sprintf("Storage moved to %s. The previous copy remains at %s.",
					moved.Directory, moved.PreviousDirectory))
			case location != nil && location.Directory != "" && location.Directory != moved.Directory:
				a.storageNotice.Set(fmt.Sprintf("Storage moved to %s. The previous copy remains at %s.",
					moved.Directory, location.Directory))
			default:
				a.storageNotice.Set("This is already the active storage directory.")
			}
		})
		return nil
	})
}

// exportMetadata asks where to save the metadata export and writes it.
func (a *App) exportMetadata() {
	a.dispatch(func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Title:       "Export metadata",
			DefaultPath: filepath.Join(userHome(), "axiomdam-metadata.ndjson"),
		})
		if err != nil {
			a.post(func() { a.notifyError(err.Error()) })
			return
		}
		if path == "" {
			return
		}
		file, err := os.Create(path)
		if err != nil {
			a.post(func() { a.notifyError(err.Error()) })
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
		defer cancel()
		exportErr := a.api.ExportMetadata(ctx, file)
		closeErr := file.Close()
		if exportErr != nil {
			a.post(func() { a.notifyError(exportErr.Error()) })
			return
		}
		if closeErr != nil {
			a.post(func() { a.notifyError(closeErr.Error()) })
			return
		}
		a.post(func() { a.notify("Metadata exported") })
	})
}
