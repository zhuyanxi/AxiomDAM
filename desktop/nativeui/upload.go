package nativeui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	// maxImportFiles is how many files one import batch takes, as the web
	// workbench allows.
	maxImportFiles = 100
	// defaultImportLimit is the upload size limit when the library does not
	// report one, matching the desktop adapter's 512 MiB default.
	defaultImportLimit = int64(512 << 20)
)

// importStatus is where one file of the import batch stands.
type importStatus string

const (
	importWaiting   importStatus = "waiting"
	importImporting importStatus = "importing"
	importDone      importStatus = "done"
	importDuplicate importStatus = "duplicate"
	importFailed    importStatus = "error"
	importCancelled importStatus = "cancelled"
)

// importJob is one file of the import sheet: which file it is, and how far it
// got.
type importJob struct {
	Index    int
	Path     string
	Name     string
	Size     int64
	Status   importStatus
	Progress int
	Error    string
}

// importSheet is the import dialog's state: the batch, the run in flight and
// the way to stop it. It lives as long as the window, so the dialog finds the
// same batch each time it opens; the signals are written from handlers, Watch
// applies and main-thread post callbacks only.
type importSheet struct {
	app     *App
	jobs    *ui.Signal[[]importJob]
	running *ui.Signal[bool]
	started *ui.Signal[bool]
	failure *ui.Signal[string]

	cancel context.CancelFunc
	// gen numbers the batch, so answers of a batch that is gone are dropped.
	gen int
}

// newImportSheet makes the import sheet's state.
func newImportSheet(a *App) *importSheet {
	return &importSheet{
		app:     a,
		jobs:    ui.NewSignalFunc([]importJob(nil), nil),
		running: ui.NewSignal(false),
		started: ui.NewSignal(false),
		failure: ui.NewSignal(""),
	}
}

// importDialog is the import sheet: choose files from this computer, or
// import the ones dropped on the window, and follow the import.
func (a *App) importDialog() {
	sheet := newImportSheet(a)
	ui.Dialog(a.importOpen, func(panel ui.Element) {
		panel.Style(s.Of(s.Width(640), s.MaxWidth(640), s.Padding(0), s.Direction(s.Vertical)))
		ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(10), s.Padding(16, 20, 10))).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
				dialogTitle("Import assets")
				ui.Text("Files are copied into this private local library.").Style(styleSmallMuted)
			})
			ui.Button("").Label("Close import").Tooltip("Close").Style(styleToolbarButton).
				Disabled(func() bool { return sheet.running.Get() }).
				OnClick(func() { a.importOpen.Set(false) }).
				Children(func() { sizedIcon(iconX, 16) })
		})
		ui.Column().Style(s.Of(s.Padding(0, 20), s.Gap(10), s.MinHeight(0))).Children(func() {
			ui.Show(func() bool { return len(sheet.jobs.Get()) == 0 }, func() {
				a.importEmptyState(sheet)
			}, func() {
				a.importJobsView(sheet)
			})
			errorLine(sheet.failure)
		})
		ui.Row().Style(styleDialogFooter).Children(func() {
			ui.Show(func() bool { return sheet.running.Get() }, func() {
				ui.Button("Cancel remaining").OnClick(func() { sheet.stop() })
			}, func() {
				ui.Show(func() bool { return len(sheet.jobs.Get()) == 0 }, func() {
					ui.Button("Cancel").OnClick(func() { a.importOpen.Set(false) })
				}, func() {
					ui.Show(func() bool { return !sheet.started.Get() }, func() {
						ui.Button("Cancel").OnClick(func() { a.importOpen.Set(false) })
						ui.Button("Choose files…").OnClick(func() { a.chooseFilesInto(sheet.choose) })
						ui.PrimaryButton(func() string {
							return "Import " + plural(len(sheet.jobs.Get()), "file", "files")
						}).OnClick(func() { sheet.start() })
					}, func() {
						ui.Show(func() bool { return sheet.failed() > 0 }, func() {
							ui.Button("Retry failed").OnClick(func() { sheet.retryFailed() })
						})
						ui.Button("Choose files…").OnClick(func() { a.chooseFilesInto(sheet.choose) })
						ui.PrimaryButton("Done").OnClick(func() {
							a.importOpen.Set(false)
							a.refresh()
						})
					})
				})
			})
		})
	})
	// The dialog's content is made anew each time it opens; the batch is
	// loaded here, in a Watch apply, so the view body never writes signals.
	ui.Watch(a.importOpen.Get, func(open, _ bool) {
		if open {
			sheet.opened(a.importPaths.Peek())
			return
		}
		sheet.closed()
		a.importPaths.Set(nil)
	})
}

// importEmptyState is the sheet before any file is chosen.
func (a *App) importEmptyState(sheet *importSheet) {
	ui.Column().Style(styleDropZone).Children(func() {
		sizedIcon(iconUpload, 34).Style(s.TextColor(s.Palette.TextMuted))
		ui.Text("Drop assets on the window").Style(s.Of(s.FontSize(16), s.FontWeight(s.Bold)))
		ui.Text("or choose the files to import from this computer").Style(styleSmallMuted)
		ui.PrimaryButton("Choose files…").OnClick(func() { a.chooseFilesInto(sheet.choose) })
		ui.Text(func() string {
			return fmt.Sprintf("Up to %d files at a time, %s each",
				maxImportFiles, formatBytes(importLimitOf(a.library.Get())))
		}).Style(styleSmallMuted)
	})
}

// importJobsView is the sheet once the batch holds files: the summary of the
// batch and the list of its files.
func (a *App) importJobsView(sheet *importSheet) {
	ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
		ui.Text(func() string {
			jobs := sheet.jobs.Get()
			switch {
			case sheet.running.Get():
				return "Importing assets…"
			case !sheet.started.Get():
				return "Ready to import"
			default:
				return fmt.Sprintf("%d of %d imported", countImported(jobs), len(jobs))
			}
		}).Style(styleBold)
		ui.Spacer()
		ui.Text(func() string {
			jobs := sheet.jobs.Get()
			var total int64
			for _, job := range jobs {
				total += job.Size
			}
			return fmt.Sprintf("%s, %s", plural(len(jobs), "file", "files"), formatBytes(total))
		}).Style(styleSmallMuted)
	})
	ui.List(func() []importJob { return sheet.jobs.Get() },
		func(job importJob) int { return job.Index },
		func(job importJob, _ ui.ListRow) { a.importJobRow(sheet, job) }).
		RowHeight(58).
		Label("Files to import").
		Style(s.Of(s.Dynamic(func() s.Attr {
			height := float32(len(sheet.jobs.Get())) * 58
			if height > 290 {
				height = 290
			}
			if height < 58 {
				height = 58
			}
			return s.Height(height)
		}), s.Radius(10), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
			s.Background(s.Palette.Surface), s.Overflow(s.Clip)))
}

// importJobRow is one file of the batch: its status, name, progress and size.
func (a *App) importJobRow(sheet *importSheet, job importJob) {
	ui.Row().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Gap(10),
		s.Padding(6, 12))).Children(func() {
		sizedIcon(importStatusIcon(job.Status), 17).
			Style(s.Of(s.TextColor(importStatusColor(job.Status)), s.NoShrink(true)))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(job.Name).Style(s.Of(styleCardTitle, s.SingleLine(true))).Tooltip(job.Path)
			ui.Text(func() string { return importJobText(job) }).
				Style(s.Of(styleSmallMuted, s.TextColor(importStatusColor(job.Status))))
			if job.Status == importImporting {
				ui.ProgressBar(float64(job.Progress) / 100.0).Style(s.Of(s.Height(3), s.Radius(2)))
			}
		})
		ui.Text(formatBytes(job.Size)).Style(s.Of(styleSmallMuted, s.Width(76), s.TextAlign(s.End)))
	})
}

// importJobText is the status line of one file of the batch.
func importJobText(job importJob) string {
	switch job.Status {
	case importImporting:
		if job.Progress >= 99 {
			return "Processing…"
		}
		return fmt.Sprintf("%d%%", job.Progress)
	case importDone:
		return "Imported"
	case importDuplicate:
		if job.Error != "" {
			return job.Error
		}
		return "Already in library"
	case importCancelled:
		return "Cancelled"
	case importFailed:
		if job.Error != "" {
			return job.Error
		}
		return "Could not be imported"
	default:
		return "Waiting"
	}
}

// importStatusIcon is the icon of one file's status.
func importStatusIcon(status importStatus) *ui.SVG {
	switch status {
	case importDone, importDuplicate:
		return iconCheck
	case importFailed:
		return iconInfo
	case importCancelled:
		return iconX
	default:
		return iconUpload
	}
}

// importStatusColor is the color of one file's status.
func importStatusColor(status importStatus) s.Color {
	switch status {
	case importDone, importDuplicate:
		return s.Palette.Success
	case importFailed:
		return s.Palette.Danger
	case importImporting:
		return s.Palette.Accent
	default:
		return s.Palette.TextMuted
	}
}

// countImported counts the files that are in the library after the batch:
// the new ones and the ones already there.
func countImported(jobs []importJob) int {
	count := 0
	for _, job := range jobs {
		if job.Status == importDone || job.Status == importDuplicate {
			count++
		}
	}
	return count
}

// opened loads the batch the dialog opens with: the files dropped on the
// window, or the ones it was told to show.
func (s *importSheet) opened(paths []string) {
	if s.running.Peek() {
		return
	}
	if len(paths) == 0 {
		s.gen++
		s.started.Set(false)
		s.failure.Set("")
		s.jobs.Set(nil)
		return
	}
	s.load(paths)
}

// closed stops a run in flight and forgets the batch.
func (s *importSheet) closed() {
	s.gen++
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.running.Set(false)
	s.started.Set(false)
	s.jobs.Set(nil)
	s.failure.Set("")
}

// load replaces the batch with paths, ready to import.
func (s *importSheet) load(paths []string) {
	s.gen++
	s.started.Set(false)
	if len(paths) > maxImportFiles {
		s.jobs.Set(nil)
		s.failure.Set(fmt.Sprintf("Choose at most %d files per batch.", maxImportFiles))
		return
	}
	s.failure.Set("")
	jobs := make([]importJob, len(paths))
	for index, path := range paths {
		jobs[index] = importJob{
			Index:  index,
			Path:   path,
			Name:   filepath.Base(path),
			Status: importWaiting,
		}
	}
	s.jobs.Set(jobs)
	s.loadSizes()
}

// choose replaces the batch with files the system's open panel returned.
func (s *importSheet) choose(paths []string) {
	if s.running.Peek() || len(paths) == 0 {
		return
	}
	s.load(paths)
}

// loadSizes reads the size of the batch's files off the main thread, so the
// sheet can show how big the batch is before the import starts.
func (s *importSheet) loadSizes() {
	jobs := s.jobs.Peek()
	if len(jobs) == 0 {
		return
	}
	paths := make([]string, len(jobs))
	for index := range jobs {
		paths[index] = jobs[index].Path
	}
	gen := s.gen
	s.app.dispatch(func() {
		sizes := make([]int64, len(paths))
		for index, path := range paths {
			if info, err := os.Stat(path); err == nil {
				sizes[index] = info.Size()
			}
		}
		s.app.post(func() {
			if s.gen != gen {
				return
			}
			jobs := s.jobs.Peek()
			if len(jobs) != len(sizes) {
				return
			}
			next := append([]importJob(nil), jobs...)
			for index := range next {
				next[index].Size = sizes[index]
			}
			s.jobs.Set(next)
		})
	})
}

// failed counts the files of the batch that can be retried.
func (s *importSheet) failed() int {
	count := 0
	for _, job := range s.jobs.Get() {
		if job.Status == importFailed || job.Status == importCancelled {
			count++
		}
	}
	return count
}

// retryFailed loads the failed files of the batch and imports them again.
func (s *importSheet) retryFailed() {
	if s.running.Peek() {
		return
	}
	var retry []string
	for _, job := range s.jobs.Get() {
		if job.Status == importFailed || job.Status == importCancelled {
			retry = append(retry, job.Path)
		}
	}
	if len(retry) == 0 {
		return
	}
	s.load(retry)
	s.start()
}

// stop cancels the import of the files that are still waiting.
func (s *importSheet) stop() {
	if s.cancel != nil {
		s.cancel()
	}
}

// start imports the batch one file after another. ImportFile may only run one
// at a time, so the loop is sequential; every write to the sheet's signals
// happens in a main-thread post callback.
func (s *importSheet) start() {
	if s.running.Peek() {
		return
	}
	jobs := s.jobs.Peek()
	if len(jobs) == 0 {
		return
	}
	if len(jobs) > maxImportFiles {
		s.failure.Set(fmt.Sprintf("Choose at most %d files per batch.", maxImportFiles))
		return
	}
	s.failure.Set("")
	s.running.Set(true)
	s.started.Set(true)
	s.gen++
	gen := s.gen
	limit := importLimitOf(s.app.library.Peek())
	collectionID := s.app.collection.Peek()
	paths := make([]string, len(jobs))
	for index, job := range jobs {
		paths[index] = job.Path
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.app.dispatch(func() {
		defer cancel()
		imported, duplicates, failures, cancelled := 0, 0, 0, 0
		var firstErr error
		for index, path := range paths {
			if ctx.Err() != nil {
				cancelled += len(paths) - index
				from := index
				s.app.post(func() {
					for at := from; at < len(paths); at++ {
						s.update(at, func(job *importJob) {
							if job.Status == importWaiting {
								job.Status = importCancelled
							}
						})
					}
				})
				break
			}
			info, statErr := os.Stat(path)
			problem := ""
			switch {
			case statErr != nil:
				problem = statErr.Error()
			case !info.Mode().IsRegular():
				problem = "Not a regular file"
			case info.Size() == 0:
				problem = "File is empty"
			case info.Size() > limit:
				problem = fmt.Sprintf("Exceeds the %s upload limit", formatBytes(limit))
			}
			if problem != "" {
				failures++
				if firstErr == nil {
					firstErr = fmt.Errorf("%s: %s", filepath.Base(path), problem)
				}
				s.app.post(func() {
					s.update(index, func(job *importJob) {
						job.Status = importFailed
						job.Error = problem
					})
				})
				continue
			}
			s.app.post(func() {
				s.update(index, func(job *importJob) {
					job.Status = importImporting
					job.Progress = 0
					job.Error = ""
				})
			})
			last := -1
			result, err := s.app.api.ImportFile(ctx, path, collectionID, "", func(done, total int64) {
				if total <= 0 {
					return
				}
				progress := int(done * 100 / total)
				if progress > 99 {
					progress = 99
				}
				if progress <= last {
					return
				}
				last = progress
				s.app.post(func() {
					s.update(index, func(job *importJob) {
						if job.Status == importImporting {
							job.Progress = progress
						}
					})
				})
			})
			if err != nil {
				if ctx.Err() != nil {
					cancelled++
					s.app.post(func() {
						s.update(index, func(job *importJob) {
							job.Status = importCancelled
							job.Error = ""
						})
					})
					continue
				}
				failures++
				if firstErr == nil {
					firstErr = fmt.Errorf("%s: %w", filepath.Base(path), err)
				}
				message := err.Error()
				s.app.post(func() {
					s.update(index, func(job *importJob) {
						job.Status = importFailed
						job.Error = message
					})
				})
				continue
			}
			imported++
			if result.Duplicate {
				duplicates++
			}
			duplicate := result.Duplicate
			inTrash := result.Duplicate && result.Asset.DeletedAt != nil
			s.app.post(func() {
				s.update(index, func(job *importJob) {
					job.Progress = 100
					job.Error = ""
					switch {
					case inTrash:
						job.Status = importDuplicate
						job.Error = "Already in trash"
					case duplicate:
						job.Status = importDuplicate
					default:
						job.Status = importDone
					}
				})
			})
		}
		s.app.post(func() {
			// The sheet may have been closed while the batch ran: its signals
			// are not touched then, but the files that arrived are refreshed
			// and reported all the same.
			current := s.gen == gen
			if current {
				s.running.Set(false)
				s.cancel = nil
			}
			s.app.refresh()
			if current || imported+duplicates > 0 {
				s.finishMessage(imported, duplicates, failures, cancelled, len(paths), firstErr)
			}
		})
	})
}

// finishMessage tells how the batch went once every file has been tried.
func (s *importSheet) finishMessage(imported, duplicates, failures, cancelled, total int, firstErr error) {
	if failures+cancelled > 0 {
		message := fmt.Sprintf("%d of %d imported", imported, total)
		if firstErr != nil {
			message += ": " + firstErr.Error()
		} else {
			message += ": import cancelled"
		}
		s.app.notifyError(message)
		return
	}
	if duplicates > 0 {
		s.app.notify(fmt.Sprintf("Imported %d files (%d already in the library)", imported, duplicates))
		return
	}
	s.app.notify("Imported " + plural(imported, "file", "files"))
}

// update changes one file of the batch, on a copy so the list notices.
func (s *importSheet) update(index int, change func(job *importJob)) {
	jobs := s.jobs.Peek()
	if index < 0 || index >= len(jobs) {
		return
	}
	next := append([]importJob(nil), jobs...)
	change(&next[index])
	s.jobs.Set(next)
}

// importLimitOf is the upload size limit of the library, as the adapter
// enforces it.
func importLimitOf(library LibraryData) int64 {
	if limit := library.Session.MaxUploadBytes; limit > 0 {
		return limit
	}
	return defaultImportLimit
}

// chooseFiles asks for files with the system's open panel and opens the import
// sheet with them.
func (a *App) chooseFiles() {
	a.chooseFilesInto(a.openImport)
}

// chooseFilesInto asks for files with the system's open panel and hands them to
// picked on the main thread. The panel is a blocking native dialog, so it runs
// off the main thread.
func (a *App) chooseFilesInto(picked func(paths []string)) {
	a.dispatch(func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title:    "Import assets",
			Multiple: true,
			Filters: []mygo.FileFilter{
				{Name: "All files"},
			},
		})
		a.post(func() {
			if err != nil {
				a.notifyError(err.Error())
				return
			}
			if len(paths) == 0 {
				return
			}
			a.importPaths.Set(paths)
			if picked != nil {
				picked(paths)
			}
		})
	})
}
