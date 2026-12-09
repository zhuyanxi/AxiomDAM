package nativeui

import (
	"context"
	"fmt"
	"maps"
	"sort"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/axiomdam/axiomdam/desktop/cloudsync"
	"github.com/axiomdam/axiomdam/desktop/localstore"
	"github.com/axiomdam/axiomdam/desktop/workspace"
)

const (
	// pageSize is how many assets a page holds, as the web workbench does.
	pageSize = 60
	// searchPause is how long typing waits before the query runs.
	searchPause = 250 * time.Millisecond
	// thumbLimit bounds how many decoded thumbnails the window keeps.
	thumbLimit = 512
	// dataTimeout bounds one data call, so a stuck disk or network never
	// leaves a view loading forever.
	dataTimeout = 60 * time.Second
)

// App is the native workbench: its state, its data loads and its view.
//
// The view runs once per window. What changes is bound to the signals below;
// UI code reads and writes those signals, calls the helpers that load,
// refresh and open things, and must not do I/O on the main thread. Handlers
// and Watch applies may write signals; view bodies may only read them.
type App struct {
	api API

	// ctx is the window's context, set when View runs. It posts work back to
	// the main thread.
	ctx *ui.Context
	// syncLoads runs data calls inline, for tests and for Render, where there
	// is no window to post to. The real window leaves it false.
	syncLoads bool
	// searchFocus focuses the search field; the top bar sets it.
	searchFocus func()
	// externalMu guards externalCtx, the context a background workspace scan
	// posts its refresh through; it is set when the view runs.
	externalMu  sync.Mutex
	externalCtx *ui.Context

	// --- navigation and filters -------------------------------------------
	nav        *ui.Signal[string] // the sidebar item chosen
	section    *ui.Signal[string] // all, favorites, shared, trash
	kind       *ui.Signal[string]
	tag        *ui.Signal[string]
	collection *ui.Signal[string]
	search     *ui.Signal[string] // the text in the search field
	query      *ui.Signal[string] // the search text applied after a pause
	sort       *ui.Signal[string]
	layout     *ui.Signal[string] // grid, list
	after      *ui.Signal[string] // YYYY-MM-DD
	before     *ui.Signal[string]
	fields     *ui.Signal[map[string]string] // custom field filters, by key
	offset     *ui.Signal[int]
	revision   *ui.Signal[int]
	fieldsOpen *ui.Signal[bool]
	dateOpen   *ui.Signal[bool]

	// --- data -------------------------------------------------------------
	library     *ui.Signal[LibraryData]
	libraryErr  *ui.Signal[string]
	page        *ui.Signal[localstore.Page]
	pageLoading *ui.Signal[bool]
	pageErr     *ui.Signal[string]
	storageErr  *ui.Signal[string]
	booted      *ui.Signal[bool]

	// --- selection and the inspector --------------------------------------
	chosen        *ui.Set[string]
	selectedID    *ui.Signal[string]
	detail        *ui.Signal[*localstore.Asset]
	detailLoading *ui.Signal[bool]
	detailErr     *ui.Signal[string]
	inspectorOpen *ui.Signal[bool]

	// --- thumbnails -------------------------------------------------------
	thumbs        *ui.Signal[map[string]ui.ImageSource]
	thumbMu       sync.Mutex
	thumbInflight map[string]bool

	// --- dialogs ----------------------------------------------------------
	settingsOpen        *ui.Signal[bool]
	settingsTab         *ui.Signal[string]
	importOpen          *ui.Signal[bool]
	importPaths         *ui.Signal[[]string]
	collectionOpen      *ui.Signal[bool]
	addToCollectionOpen *ui.Signal[bool]
	addToCollectionIDs  []string
	dragOver            *ui.Signal[bool]

	confirmOpen        *ui.Signal[bool]
	confirmTitle       *ui.Signal[string]
	confirmMessage     *ui.Signal[string]
	confirmAction      *ui.Signal[string]
	confirmDestructive *ui.Signal[bool]
	confirmBusy        *ui.Signal[bool]
	confirmErr         *ui.Signal[string]
	confirmSuccess     *ui.Signal[string]
	confirmRun         func(ctx context.Context) error

	// --- local storage and cloud sync (settings sheet) --------------------
	storageLocation *ui.Signal[*StorageLocation]
	storageLoading  *ui.Signal[bool]
	storageSheetErr *ui.Signal[string]
	storageNotice   *ui.Signal[string]
	cloudSettings   *ui.Signal[*cloudsync.Settings]
	cloudStatus     *ui.Signal[*cloudsync.Status]
	cloudLoading    *ui.Signal[bool]
	cloudSheetErr   *ui.Signal[string]
	cloudNotice     *ui.Signal[string]

	// --- workspaces -------------------------------------------------------
	workspaces          *ui.Signal[[]workspace.Workspace]
	workspacesErr       *ui.Signal[string]
	workspacesLoading   *ui.Signal[bool]
	workspaceDialogOpen *ui.Signal[bool]
	workspaceName       *ui.Signal[string]
	workspacePath       *ui.Signal[string]
	workspaceErr        *ui.Signal[string]
	workspaceBusy       *ui.Signal[bool]
	workspaceRevision   *ui.Signal[int]

	// --- generation counters, so stale answers are dropped ----------------
	pageGen   int
	libGen    int
	detailGen int
}

// NewApp makes the workbench on api. Signals are made here, before any
// window, so handlers and menus may use them as soon as the window opens.
func NewApp(api API) *App {
	a := &App{api: api}

	a.nav = ui.NewSignal("all")
	a.section = ui.NewSignal("all")
	a.kind = ui.NewSignal("")
	a.tag = ui.NewSignal("")
	a.collection = ui.NewSignal("")
	a.search = ui.NewSignal("")
	a.query = ui.NewSignal("")
	a.sort = ui.NewSignal("newest")
	a.layout = ui.NewSignal("grid")
	a.after = ui.NewSignal("")
	a.before = ui.NewSignal("")
	a.fields = ui.NewSignalFunc[map[string]string](nil, nil)
	a.offset = ui.NewSignal(0)
	a.revision = ui.NewSignal(0)
	a.fieldsOpen = ui.NewSignal(false)
	a.dateOpen = ui.NewSignal(false)

	a.library = ui.NewSignalFunc(LibraryData{}, nil)
	a.libraryErr = ui.NewSignal("")
	a.page = ui.NewSignalFunc(localstore.Page{}, nil)
	a.pageLoading = ui.NewSignal(false)
	a.pageErr = ui.NewSignal("")
	a.storageErr = ui.NewSignal("")
	a.booted = ui.NewSignal(false)

	a.chosen = ui.NewSet[string]()
	a.selectedID = ui.NewSignal("")
	a.detail = ui.NewSignal[*localstore.Asset](nil)
	a.detailLoading = ui.NewSignal(false)
	a.detailErr = ui.NewSignal("")
	a.inspectorOpen = ui.NewSignal(false)

	a.thumbs = ui.NewSignalFunc[map[string]ui.ImageSource](nil, nil)
	a.thumbInflight = make(map[string]bool)

	a.settingsOpen = ui.NewSignal(false)
	a.settingsTab = ui.NewSignal("metadata")
	a.importOpen = ui.NewSignal(false)
	a.importPaths = ui.NewSignalFunc[[]string](nil, nil)
	a.collectionOpen = ui.NewSignal(false)
	a.addToCollectionOpen = ui.NewSignal(false)
	a.dragOver = ui.NewSignal(false)

	a.confirmOpen = ui.NewSignal(false)
	a.confirmTitle = ui.NewSignal("")
	a.confirmMessage = ui.NewSignal("")
	a.confirmAction = ui.NewSignal("Confirm")
	a.confirmDestructive = ui.NewSignal(false)
	a.confirmBusy = ui.NewSignal(false)
	a.confirmErr = ui.NewSignal("")
	a.confirmSuccess = ui.NewSignal("")

	a.storageLocation = ui.NewSignal[*StorageLocation](nil)
	a.storageLoading = ui.NewSignal(false)
	a.storageSheetErr = ui.NewSignal("")
	a.storageNotice = ui.NewSignal("")
	a.cloudSettings = ui.NewSignal[*cloudsync.Settings](nil)
	a.cloudStatus = ui.NewSignal[*cloudsync.Status](nil)
	a.cloudLoading = ui.NewSignal(false)
	a.cloudSheetErr = ui.NewSignal("")
	a.cloudNotice = ui.NewSignal("")

	a.workspaces = ui.NewSignalFunc[[]workspace.Workspace](nil, nil)
	a.workspacesErr = ui.NewSignal("")
	a.workspacesLoading = ui.NewSignal(false)
	a.workspaceDialogOpen = ui.NewSignal(false)
	a.workspaceName = ui.NewSignal("")
	a.workspacePath = ui.NewSignal("")
	a.workspaceErr = ui.NewSignal("")
	a.workspaceBusy = ui.NewSignal(false)
	a.workspaceRevision = ui.NewSignal(0)

	return a
}

// View is the window's view: it runs once, after the window is made.
func (a *App) View() {
	c := ui.Current()
	a.ctx = c
	a.externalMu.Lock()
	a.externalCtx = c
	a.externalMu.Unlock()

	a.watch()
	a.shortcuts()

	ui.Column().Style(styleRoot).
		OnFileDrop(a.importPathsFromDrop).
		OnFileDragOver(a.setDragOver).
		Children(func() {
			a.workbench()
			ui.Show(func() bool { return !a.booted.Get() }, a.bootScreen)
			a.confirmDialog()
			a.collectionDialog()
			a.importDialog()
			a.workspaceDialog()
			a.settingsSheet()
		})
}

// workbench is the shell: the top bar, the panes and the status bar.
func (a *App) workbench() {
	ui.Column().Style(styleRoot).Children(func() {
		a.topBar()
		ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
			a.sidebar()
			ui.Column().Style(styleMain).Children(func() {
				a.heading()
				a.filtersBar()
				a.selectionBar()
				a.banners()
				a.results()
				a.pagination()
			})
			a.inspectorPane()
		})
		a.statusBar()
		ui.Show(a.dragOver, func() {
			ui.Box().Style(s.Of(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
				s.Background(s.RGBA(0, 0, 0, 0.28)), s.Align(s.Center), s.Justify(s.Center))).Children(func() {
				ui.Column().Style(styleDropOver).Children(func() {
					ui.Text("Drop assets to import").Style(s.FontSize(22), s.FontWeight(s.Bold))
					ui.Text("Up to 100 files at a time").Style(styleSmallMuted)
				})
			})
		})
	})
}

// bootScreen shows while the library opens, or why it could not.
func (a *App) bootScreen() {
	ui.Column().Style(s.Of(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
		s.Align(s.Center), s.Justify(s.Center), s.Background(s.Palette.Background))).Children(func() {
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Spinner()
			ui.Text("Opening your library…").Style(styleMuted)
		})
		ui.Show(func() bool { return a.libraryErr.Get() != "" }, func() {
			ui.Column().Style(s.Of(s.Width(520), s.MaxWidth(s.Percent(80)), s.Padding(18), s.Gap(10),
				s.Radius(10), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Danger))).Children(func() {
				ui.Text("Local library unavailable").Style(styleBold)
				ui.Text(func() string { return a.libraryErr.Get() }).Style(styleSmallMuted)
				ui.PrimaryButton("Retry").OnClick(func() {
					a.libraryErr.Set("")
					a.refresh()
				})
			})
		})
	})
}

// watch sets the effects that follow the window's state: the search debounce,
// the data loads and the detail load of the selected asset.
func (a *App) watch() {
	// Typing waits a moment, then the query applies.
	var cancelSearch func()
	ui.Watch(a.search.Get, func(value, _ string) {
		if cancelSearch != nil {
			cancelSearch()
		}
		cancelSearch = a.ctx.After(searchPause, func() {
			a.query.Set(value)
			a.offset.Set(0)
			a.chosen.Clear()
		})
	})
	// The list follows the search, filters and revision.
	ui.Watch(a.listKey, func(key, previous string) {
		if previous != "" && key != previous {
			a.chosen.Clear()
		}
		a.loadPage()
	})
	// The library summary follows the revision.
	ui.Watch(a.revision.Get, func(_, _ int) { a.loadLibrary() })
	// The sidebar's choice follows the filters.
	ui.Watch(a.nav.Get, func(value, previous string) {
		if value == previous || value == a.computedNav() {
			return
		}
		a.applyNav(value)
	})
	// Choosing assets: one opens its details, several keep the inspector on
	// the last one.
	ui.Watch(a.chosen.Len, func(count, _ int) {
		if count == 1 {
			if keys := a.chosen.Keys(); len(keys) == 1 {
				a.openAsset(keys[0])
			}
		}
	})
	// The inspector follows the selection.
	ui.Watch(a.selectedID.Get, func(_, _ string) { a.loadDetail() })
	// The workspace list follows background scans, and is polled while its
	// settings tab shows.
	a.watchWorkspaces()
}

// shortcuts installs the window's keyboard shortcuts.
func (a *App) shortcuts() {
	ui.Shortcut(ui.Cmd, ui.KeyF, func() {
		if a.searchFocus != nil {
			a.searchFocus()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyO, func() { a.openImport(nil) })
	ui.Shortcut(ui.Cmd, ui.KeyI, func() {
		if a.selectedID.Peek() == "" {
			return
		}
		a.inspectorOpen.Set(!a.inspectorOpen.Peek())
	})
	ui.Shortcut(ui.Cmd, ui.Key1, func() { a.layout.Set("grid") })
	ui.Shortcut(ui.Cmd, ui.Key2, func() { a.layout.Set("list") })
	ui.Shortcut(ui.Cmd, ui.KeyA, func() {
		if a.ctx != nil && a.ctx.FocusTakesText() {
			return
		}
		page := a.page.Peek()
		for _, asset := range page.Items {
			if a.section.Peek() != "trash" {
				a.chosen.Add(asset.ID)
			}
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyBackspace, func() {
		ids := a.chosen.Keys()
		if len(ids) > 0 && a.section.Peek() != "trash" {
			a.trashSelected(ids)
		}
	})
	ui.Shortcut(0, ui.KeyEscape, func() {
		if a.selectedID.Peek() != "" {
			a.closeInspector()
		}
	})
}

// --- navigation -----------------------------------------------------------

// showSection shows a library section: all assets, favorites, shared, trash.
func (a *App) showSection(section string) {
	a.section.Set(section)
	a.kind.Set("")
	a.tag.Set("")
	a.collection.Set("")
	a.offset.Set(0)
	a.chosen.Clear()
	a.nav.Set(section)
}

// filterKind filters the list by file kind.
func (a *App) filterKind(kind string) {
	a.kind.Set(kind)
	a.offset.Set(0)
	a.chosen.Clear()
	a.syncNav()
}

// filterTag filters the list by a tag, or clears the tag when it is the
// current one.
func (a *App) filterTag(tag string) {
	if a.tag.Peek() == tag {
		tag = ""
	}
	a.tag.Set(tag)
	a.offset.Set(0)
	a.chosen.Clear()
	a.syncNav()
}

// showCollection filters the list by a collection.
func (a *App) showCollection(id string) {
	a.section.Set("all")
	a.kind.Set("")
	a.tag.Set("")
	a.collection.Set(id)
	a.offset.Set(0)
	a.chosen.Clear()
	a.nav.Set("collection:" + id)
}

// clearFilters clears the search, tag, kind, collection, field and date
// filters of the current section.
func (a *App) clearFilters() {
	a.search.Set("")
	a.query.Set("")
	a.tag.Set("")
	a.kind.Set("")
	a.collection.Set("")
	a.after.Set("")
	a.before.Set("")
	a.fields.Set(nil)
	a.offset.Set(0)
	a.chosen.Clear()
	a.nav.Set(a.section.Peek())
}

// filtersActive reports whether any filter besides the section is set.
func (a *App) filtersActive() bool {
	return a.search.Peek() != "" || a.query.Peek() != "" || a.kind.Peek() != "" ||
		a.tag.Peek() != "" || a.collection.Peek() != "" || a.after.Peek() != "" ||
		a.before.Peek() != "" || len(a.fields.Peek()) > 0
}

// filtersOn is filtersActive for bindings: it reads the signals with Get, so
// what shows follows them.
func (a *App) filtersOn() bool {
	return a.search.Get() != "" || a.query.Get() != "" || a.kind.Get() != "" ||
		a.tag.Get() != "" || a.collection.Get() != "" || a.after.Get() != "" ||
		a.before.Get() != "" || len(a.fields.Get()) > 0
}

// syncNav highlights the sidebar item that matches the filters.
func (a *App) syncNav() {
	a.nav.Set(a.computedNav())
}

// computedNav returns the sidebar item the current filters match.
func (a *App) computedNav() string {
	switch {
	case a.collection.Peek() != "":
		for _, target := range a.workspaces.Peek() {
			if target.CollectionID == a.collection.Peek() {
				return "workspace:" + target.ID
			}
		}
		return "collection:" + a.collection.Peek()
	case a.tag.Peek() != "":
		return "tag:" + a.tag.Peek()
	case a.section.Peek() != "all":
		return a.section.Peek()
	case a.kind.Peek() != "":
		return "kind:" + a.kind.Peek()
	default:
		return "all"
	}
}

// applyNav filters the list by the sidebar item the user chose.
func (a *App) applyNav(value string) {
	if value == "collection:new" {
		a.collectionOpen.Set(true)
		a.nav.Set(a.computedNav())
		return
	}
	if value == "workspace:new" {
		a.AddWorkspace()
		a.nav.Set(a.computedNav())
		return
	}
	if strings.HasPrefix(value, "workspace:") {
		id := strings.TrimPrefix(value, "workspace:")
		for _, target := range a.workspaces.Peek() {
			if target.ID != id || target.CollectionID == "" {
				continue
			}
			a.section.Set("all")
			a.kind.Set("")
			a.tag.Set("")
			a.collection.Set(target.CollectionID)
			a.offset.Set(0)
			a.chosen.Clear()
			a.nav.Set("workspace:" + id)
			return
		}
		a.nav.Set(a.computedNav())
		return
	}
	switch {
	case strings.HasPrefix(value, "collection:"):
		a.collection.Set(strings.TrimPrefix(value, "collection:"))
		a.section.Set("all")
		a.kind.Set("")
		a.tag.Set("")
	case strings.HasPrefix(value, "tag:"):
		a.tag.Set(strings.TrimPrefix(value, "tag:"))
		a.section.Set("all")
		a.kind.Set("")
		a.collection.Set("")
	case strings.HasPrefix(value, "kind:"):
		a.kind.Set(strings.TrimPrefix(value, "kind:"))
		a.section.Set("all")
		a.tag.Set("")
		a.collection.Set("")
	default:
		a.section.Set(value)
		a.kind.Set("")
		a.tag.Set("")
		a.collection.Set("")
	}
	a.offset.Set(0)
	a.chosen.Clear()
}

// pageTitle is the heading of the library page.
func (a *App) pageTitle() string {
	if collection := a.collection.Get(); collection != "" {
		for _, item := range a.library.Get().Collections {
			if item.ID == collection {
				return item.Name
			}
		}
		return "Collection"
	}
	if kind := a.kind.Get(); kind != "" {
		return kindLabel(kind)
	}
	return sectionLabel(a.section.Get())
}

// activeCollection returns the collection the list is filtered by, if any.
func (a *App) activeCollection() *localstore.Collection {
	id := a.collection.Get()
	if id == "" {
		return nil
	}
	collections := a.library.Get().Collections
	for i := range collections {
		if collections[i].ID == id {
			return &collections[i]
		}
	}
	return nil
}

// --- filters and loading --------------------------------------------------

// filterState builds the data filter the list loads with.
func (a *App) filterState() localstore.Filter {
	fields := maps.Clone(a.fields.Peek())
	return localstore.Filter{
		Query:      a.query.Peek(),
		Tag:        a.tag.Peek(),
		Kind:       a.kind.Peek(),
		Collection: a.collection.Peek(),
		Sort:       a.sort.Peek(),
		Favorite:   a.section.Peek() == "favorites",
		Shared:     a.section.Peek() == "shared",
		Trash:      a.section.Peek() == "trash",
		Fields:     fields,
		After:      dateAt(a.after.Peek(), false),
		Before:     dateAt(a.before.Peek(), true),
		Limit:      pageSize,
		Offset:     a.offset.Peek(),
	}
}

// filterKey is a stable description of the filter, for Watch. It reads the
// signals with Get, so that the watch follows them; listKey adds the revision.
func (a *App) filterKey() string {
	fields := a.fields.Get()
	var builder strings.Builder
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	builder.WriteString(a.section.Get())
	builder.WriteByte('|')
	builder.WriteString(a.kind.Get())
	builder.WriteByte('|')
	builder.WriteString(a.tag.Get())
	builder.WriteByte('|')
	builder.WriteString(a.collection.Get())
	builder.WriteByte('|')
	builder.WriteString(a.query.Get())
	builder.WriteByte('|')
	builder.WriteString(a.sort.Get())
	builder.WriteByte('|')
	builder.WriteString(a.after.Get())
	builder.WriteByte('|')
	builder.WriteString(a.before.Get())
	builder.WriteByte('|')
	builder.WriteString(fmt.Sprint(a.offset.Get()))
	for _, key := range keys {
		builder.WriteByte('|')
		builder.WriteString(key)
		builder.WriteByte('=')
		builder.WriteString(fields[key])
	}
	return builder.String()
}

// listKey combines the filter and the revision: a mutation reloads the list.
func (a *App) listKey() string {
	return fmt.Sprint(a.revision.Get()) + "|" + a.filterKey()
}

// refresh asks the list and the library to load again.
func (a *App) refresh() {
	a.revision.Update(func(value int) int { return value + 1 })
}

// loadLibrary loads the library summary, the storage capacity and the
// session facts.
func (a *App) loadLibrary() {
	a.libGen++
	gen := a.libGen
	runAsync(a,
		func() (LibraryData, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			return a.api.Library(ctx)
		},
		func(data LibraryData, err error) {
			if gen != a.libGen {
				return
			}
			if err != nil {
				a.libraryErr.Set(err.Error())
				return
			}
			a.libraryErr.Set("")
			a.library.Set(data)
			a.storageErr.Set("")
			a.booted.Set(true)
		})
}

// loadPage loads the page of assets the filters select.
func (a *App) loadPage() {
	filter := a.filterState()
	a.pageGen++
	gen := a.pageGen
	a.pageLoading.Set(true)
	runAsync(a,
		func() (localstore.Page, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			return a.api.ListAssets(ctx, filter)
		},
		func(page localstore.Page, err error) {
			if gen != a.pageGen {
				return
			}
			a.pageLoading.Set(false)
			if err != nil {
				a.pageErr.Set(err.Error())
				return
			}
			a.pageErr.Set("")
			a.page.Set(page)
			if page.Total > 0 && a.offset.Peek() >= page.Total {
				last := ((page.Total - 1) / pageSize) * pageSize
				if last != a.offset.Peek() {
					a.offset.Set(last)
				}
			}
		})
}

// loadDetail loads the selected asset, or clears the inspector's data.
func (a *App) loadDetail() {
	id := a.selectedID.Peek()
	a.detailGen++
	gen := a.detailGen
	if id == "" {
		a.detail.Set(nil)
		a.detailErr.Set("")
		a.detailLoading.Set(false)
		return
	}
	a.detailLoading.Set(true)
	runAsync(a,
		func() (*localstore.Asset, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			asset, err := a.api.GetAsset(ctx, id)
			return &asset, err
		},
		func(asset *localstore.Asset, err error) {
			if gen != a.detailGen {
				return
			}
			a.detailLoading.Set(false)
			if err != nil {
				a.detailErr.Set(err.Error())
				return
			}
			a.detailErr.Set("")
			a.detail.Set(asset)
		})
}

// openAsset selects an asset and opens the inspector.
func (a *App) openAsset(id string) {
	if id == "" {
		return
	}
	a.selectedID.Set(id)
	a.inspectorOpen.Set(true)
}

// closeInspector closes the inspector and drops the selected asset.
func (a *App) closeInspector() {
	a.inspectorOpen.Set(false)
	a.selectedID.Set("")
}

// applyAsset replaces the inspector's asset when it is the same one.
func (a *App) applyAsset(asset *localstore.Asset) {
	if asset == nil {
		return
	}
	if current := a.detail.Peek(); current != nil && current.ID == asset.ID {
		a.detail.Set(asset)
	}
}

// notify shows a message toast.
func (a *App) notify(message string) {
	if a.ctx != nil {
		a.ctx.Toast(message)
	}
}

// notifyError shows an error toast.
func (a *App) notifyError(message string) {
	if a.ctx == nil {
		return
	}
	a.ctx.AddToast(ui.Toast{Title: "That did not work", Description: message, Type: "error"})
}

// ask opens the confirmation dialog and runs run when the user confirms.
// success, when set, is the toast shown and the lists refreshed after it
// works.
func (a *App) ask(title, message, action, success string, destructive bool, run func(ctx context.Context) error) {
	a.confirmTitle.Set(title)
	a.confirmMessage.Set(message)
	a.confirmAction.Set(action)
	a.confirmDestructive.Set(destructive)
	a.confirmSuccess.Set(success)
	a.confirmErr.Set("")
	a.confirmRun = run
	a.confirmOpen.Set(true)
}

// confirmDone closes the confirmation dialog, clears its state and refreshes
// the lists.
func (a *App) confirmDone() {
	a.confirmOpen.Set(false)
	a.confirmBusy.Set(false)
	a.confirmRun = nil
	a.confirmErr.Set("")
}

// --- thumbnails -----------------------------------------------------------

// thumbnailSource returns the decoded thumbnail of an asset's current
// version, and asks for it when it is not loaded yet. It is meant to be read
// from Image's source function, which follows the cache.
func (a *App) thumbnailSource(asset localstore.Asset) ui.ImageSource {
	version := asset.CurrentVersion
	if version.ThumbnailRef == "" {
		return nil
	}
	if source, ok := a.thumbs.Peek()[version.ThumbnailRef]; ok {
		return source
	}
	a.queueThumbnail(version)
	return nil
}

// queueThumbnail decodes a thumbnail off the main thread and puts it in the
// cache.
func (a *App) queueThumbnail(version localstore.Version) {
	// Tests and Render preload the thumbnails they want to see; the main
	// thread has no window to post to and must not load them itself.
	if a.syncLoads {
		return
	}
	ref := version.ThumbnailRef
	if ref == "" {
		return
	}
	a.thumbMu.Lock()
	if a.thumbInflight[ref] {
		a.thumbMu.Unlock()
		return
	}
	a.thumbInflight[ref] = true
	a.thumbMu.Unlock()

	a.dispatch(func() {
		ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
		defer cancel()
		data, err := a.api.Thumbnail(ctx, version)
		if err != nil || len(data) == 0 {
			a.thumbMu.Lock()
			delete(a.thumbInflight, ref)
			a.thumbMu.Unlock()
			return
		}
		bitmap, err := ui.DecodeBitmapScaled(data, 400)
		if err != nil {
			a.thumbMu.Lock()
			delete(a.thumbInflight, ref)
			a.thumbMu.Unlock()
			return
		}
		a.post(func() {
			cache := maps.Clone(a.thumbs.Peek())
			if cache == nil {
				cache = make(map[string]ui.ImageSource, 64)
			}
			cache[ref] = bitmap
			for key := range cache {
				if len(cache) <= thumbLimit {
					break
				}
				if key != ref {
					delete(cache, key)
				}
			}
			a.thumbMu.Lock()
			delete(a.thumbInflight, ref)
			a.thumbMu.Unlock()
			a.thumbs.Set(cache)
		})
	})
}

// WorkspaceChanged is called from the workspace watcher when a scan imported
// or marked files: it refreshes the library on the window's thread and tells
// the settings sheet to reload its list.
func (a *App) WorkspaceChanged(change workspace.Change) {
	a.externalMu.Lock()
	ctx := a.externalCtx
	a.externalMu.Unlock()
	if ctx == nil {
		return // The window is not open yet; the first load reads the state.
	}
	ctx.Post(func() {
		a.workspaceRevision.Update(func(value int) int { return value + 1 })
		if change.Added+change.Updated+change.Removed > 0 {
			a.refresh()
			if change.Message != "" {
				a.notify(change.Message)
			}
		}
		if change.Err != "" {
			a.notifyError(change.Err)
		}
	})
}

// --- dispatch -------------------------------------------------------------

// runAsync runs fetch off the main thread and apply back on it. With
// syncLoads set, both run inline, for tests and Render.
func runAsync[T any](a *App, fetch func() (T, error), apply func(T, error)) {
	if a.syncLoads || a.ctx == nil {
		value, err := fetch()
		apply(value, err)
		return
	}
	ctx := a.ctx
	go func() {
		value, err := fetch()
		ctx.Post(func() { apply(value, err) })
	}()
}

// dispatch runs fn off the main thread.
func (a *App) dispatch(fn func()) {
	if a.syncLoads {
		fn()
		return
	}
	go fn()
}

// post runs fn on the main thread.
func (a *App) post(fn func()) {
	if a.syncLoads || a.ctx == nil {
		fn()
		return
	}
	a.ctx.Post(fn)
}

// --- import and drag and drop --------------------------------------------

// openImport opens the import sheet, with files when given.
func (a *App) openImport(paths []string) {
	a.importPaths.Set(paths)
	a.importOpen.Set(true)
}

// importPathsFromDrop starts an import of files dropped on the window.
func (a *App) importPathsFromDrop(paths []string) {
	if len(paths) == 0 {
		return
	}
	a.dragOver.Set(false)
	a.openImport(paths)
}

// setDragOver highlights the window while files are dragged over it.
func (a *App) setDragOver(over bool) {
	a.dragOver.Set(over)
}

// --- handles for the app menu and the window chrome ----------------------

// Import opens the import sheet.
func (a *App) Import() { a.openImport(nil) }

// ShowGrid switches the list to the grid.
func (a *App) ShowGrid() { a.layout.Set("grid") }

// ShowList switches the list to the rows.
func (a *App) ShowList() { a.layout.Set("list") }

// RefreshLibrary loads the library and the list again.
func (a *App) RefreshLibrary() { a.refresh() }

// ToggleInspector shows or hides the selected asset's details.
func (a *App) ToggleInspector() {
	if a.selectedID.Peek() == "" {
		return
	}
	a.inspectorOpen.Set(!a.inspectorOpen.Peek())
}

// SelectAllOnPage selects every asset the current page shows.
func (a *App) SelectAllOnPage() {
	for _, asset := range a.page.Peek().Items {
		if a.section.Peek() != "trash" {
			a.chosen.Add(asset.ID)
		}
	}
}

// TrashSelected moves the selected assets to the trash.
func (a *App) TrashSelected() {
	if a.section.Peek() != "trash" {
		a.trashSelected(a.chosen.Keys())
	}
}

// Settings opens the library settings.
func (a *App) Settings() { a.settingsOpen.Set(true) }
