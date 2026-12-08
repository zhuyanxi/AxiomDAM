package nativeui

import (
	"context"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/axiomdam/axiomdam/desktop/localstore"
)

// maxCollectionName is the longest collection name the catalog takes.
const maxCollectionName = 100

// selectionBar is the toolbar of the multi-selection: what is chosen, and what
// can be done with it.
func (a *App) selectionBar() {
	ui.Show(func() bool { return a.chosen.Len() > 0 }, func() {
		ui.Row().Style(s.Of(styleBanner, s.Gap(10), s.Padding(8, 14), s.Margin(0, 20, 6))).Children(func() {
			sizedIcon(iconCheck, 15).Style(s.TextColor(s.Palette.Accent))
			ui.Text(func() string {
				return plural(a.chosen.Len(), "asset selected", "assets selected")
			}).Style(styleBold)
			ui.Spacer()
			ui.Button("Clear").OnClick(func() { a.chosen.Clear() })
			ui.Show(func() bool { return a.section.Get() == "trash" }, func() {
				ui.Button("Restore").OnClick(func() { a.restoreSelected(a.chosen.Keys()) })
			}, func() {
				ui.Show(func() bool { return len(a.library.Get().Collections) == 0 }, func() {
					ui.Button("New collection…").OnClick(func() { a.collectionOpen.Set(true) })
				}, func() {
					ui.Button("Add to collection…").OnClick(func() { a.addToCollection(a.chosen.Keys()) })
				})
				ui.Button("Move to trash").Style(s.Of(s.TextColor(s.Palette.Danger))).
					OnClick(func() { a.trashSelected(a.chosen.Keys()) })
			})
		})
	})
}

// keepOnlyChosen keeps the assets that failed selected, so a retry starts from
// them. It runs on the main thread, after the bulk action.
func (a *App) keepOnlyChosen(failed []string) {
	a.chosen.Clear()
	for _, id := range failed {
		a.chosen.Add(id)
	}
}

// trashSelected asks, then moves the chosen assets to the trash.
func (a *App) trashSelected(ids []string) {
	if len(ids) == 0 {
		return
	}
	count := len(ids)
	a.ask("Move selected assets to trash?",
		"Shared links for these assets will be revoked. Originals and version history will be kept.",
		"Move to trash", plural(count, "asset moved to trash", "assets moved to trash"), true,
		func(ctx context.Context) error {
			failed := make([]string, 0)
			var firstErr error
			for _, id := range ids {
				if err := a.api.TrashAsset(ctx, id); err != nil {
					failed = append(failed, id)
					if firstErr == nil {
						firstErr = err
					}
				}
			}
			a.post(func() { a.keepOnlyChosen(failed) })
			if len(failed) > 0 {
				return fmt.Errorf("%d of %d could not be moved: %v", len(failed), count, firstErr)
			}
			return nil
		})
}

// restoreSelected restores the chosen assets from the trash.
func (a *App) restoreSelected(ids []string) {
	if len(ids) == 0 {
		return
	}
	count := len(ids)
	a.ask("Restore selected assets?",
		"They will come back to the library where they were.",
		"Restore", plural(count, "asset restored", "assets restored"), false,
		func(ctx context.Context) error {
			failed := make([]string, 0)
			var firstErr error
			for _, id := range ids {
				if _, err := a.api.RestoreAsset(ctx, id); err != nil {
					failed = append(failed, id)
					if firstErr == nil {
						firstErr = err
					}
				}
			}
			a.post(func() { a.keepOnlyChosen(failed) })
			if len(failed) > 0 {
				return fmt.Errorf("%d of %d could not be restored: %v", len(failed), count, firstErr)
			}
			return nil
		})
}

// collectionDialog is the "New collection" sheet, and the sheet that adds the
// chosen assets to a collection.
func (a *App) collectionDialog() {
	ui.Dialog(a.collectionOpen, func(panel ui.Element) {
		name := ui.NewSignal("")
		busy := ui.NewSignal(false)
		failure := ui.NewSignal("")
		panel.Style(s.Of(s.Width(440), s.MaxWidth(440), s.Padding(24), s.Gap(12)))
		dialogTitle("New collection")
		fieldColumn("Name", func() {
			input := ui.TextInput(name).Placeholder("Untitled collection").MaxLength(maxCollectionName).
				OnSubmit(func() { createCollectionFromSheet(a, name, busy, failure) })
			input.Label("Collection name")
			input.Focus()
		})
		errorLine(failure)
		dialogButtons(func() {
			ui.Button("Cancel").Disabled(func() bool { return busy.Get() }).OnClick(func() {
				a.collectionOpen.Set(false)
			})
			ui.PrimaryButton("Create collection").Disabled(func() bool {
				return busy.Get() || strings.TrimSpace(name.Get()) == ""
			}).OnClick(func() {
				createCollectionFromSheet(a, name, busy, failure)
			})
		})
	})
	a.addToCollectionDialog()
}

// createCollection creates the collection the new collection sheet names.
func createCollectionFromSheet(a *App, name *ui.Signal[string], busy *ui.Signal[bool], failure *ui.Signal[string]) {
	value := strings.TrimSpace(name.Peek())
	if value == "" {
		failure.Set("Enter a name for the collection.")
		return
	}
	if len([]rune(value)) > maxCollectionName {
		failure.Set(fmt.Sprintf("Collection names are at most %d characters.", maxCollectionName))
		return
	}
	busy.Set(true)
	failure.Set("")
	runAsync(a,
		func() (localstore.Collection, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			return a.api.CreateCollection(ctx, value)
		},
		func(collection localstore.Collection, err error) {
			busy.Set(false)
			if err != nil {
				failure.Set(err.Error())
				return
			}
			a.collectionOpen.Set(false)
			a.refresh()
			a.showCollection(collection.ID)
			a.notify("Collection created")
		})
}

// addToCollection asks which collection the assets join, then adds them.
func (a *App) addToCollection(ids []string) {
	if len(ids) == 0 {
		return
	}
	if len(a.library.Peek().Collections) == 0 {
		a.collectionOpen.Set(true)
		return
	}
	a.addToCollectionIDs = append([]string(nil), ids...)
	a.addToCollectionOpen.Set(true)
}

// addToCollectionDialog is the "Add to collection" sheet.
func (a *App) addToCollectionDialog() {
	ui.Dialog(a.addToCollectionOpen, func(panel ui.Element) {
		collections := append([]localstore.Collection(nil), a.library.Peek().Collections...)
		names := make([]string, 0, len(collections))
		for _, collection := range collections {
			names = append(names, collection.Name)
		}
		initial := ""
		if len(names) > 0 {
			initial = names[0]
		}
		target := ui.NewSignal(initial)
		busy := ui.NewSignal(false)
		failure := ui.NewSignal("")
		ids := append([]string(nil), a.addToCollectionIDs...)
		panel.Style(s.Of(s.Width(460), s.MaxWidth(460), s.Padding(24), s.Gap(12)))
		dialogTitle("Add to collection")
		ui.Show(func() bool { return len(collections) == 0 }, func() {
			ui.Text("Create a collection first.").Style(styleMuted)
			ui.PrimaryButton("New collection…").OnClick(func() {
				a.addToCollectionOpen.Set(false)
				a.collectionOpen.Set(true)
			})
		}, func() {
			ui.Text(fmt.Sprintf("Add %s to a collection.", plural(len(ids), "asset", "assets"))).Style(styleMuted)
			fieldColumn("Collection to add to", func() {
				ui.Select(target, names).Label("Collection")
			})
			errorLine(failure)
			dialogButtons(func() {
				ui.Button("Cancel").Disabled(func() bool { return busy.Get() }).OnClick(func() {
					a.addToCollectionOpen.Set(false)
				})
				ui.PrimaryButton(func() string {
					if busy.Get() {
						return "Adding…"
					}
					return "Add assets"
				}).Disabled(func() bool { return busy.Get() }).OnClick(func() {
					addAssetsToCollection(a, target, collections, ids, busy, failure)
				})
			})
		})
	})
}

// addToCollection adds assets to the collection the sheet chose: the choice is
// a name, mapped back to the collection's ID, and each asset keeps the
// collections it is already in.
func addAssetsToCollection(a *App, target *ui.Signal[string], collections []localstore.Collection, ids []string, busy *ui.Signal[bool], failure *ui.Signal[string]) {
	collectionID := collectionIDByName(collections, target.Peek())
	if collectionID == "" {
		failure.Set("Choose a collection to add the assets to.")
		return
	}
	busy.Set(true)
	failure.Set("")
	count := len(ids)
	runAsync(a,
		func() ([]string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			failed := make([]string, 0)
			var firstErr error
			for _, id := range ids {
				asset, err := a.api.GetAsset(ctx, id)
				if err != nil {
					failed = append(failed, id)
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
				membership := make([]string, 0, len(asset.Collections)+1)
				seen := false
				for _, collection := range asset.Collections {
					if collection.ID == collectionID {
						seen = true
					}
					membership = append(membership, collection.ID)
				}
				if !seen {
					membership = append(membership, collectionID)
				}
				if _, err := a.api.SetCollections(ctx, id, membership); err != nil {
					failed = append(failed, id)
					if firstErr == nil {
						firstErr = err
					}
				}
			}
			if len(failed) > 0 {
				return failed, fmt.Errorf("%d of %d could not be added: %v", len(failed), count, firstErr)
			}
			return nil, nil
		},
		func(failed []string, err error) {
			busy.Set(false)
			if err != nil {
				failure.Set(err.Error())
				a.keepOnlyChosen(failed)
				return
			}
			a.addToCollectionOpen.Set(false)
			a.addToCollectionIDs = nil
			a.chosen.Clear()
			a.refresh()
			a.notify(plural(count, "asset added to collection", "assets added to collection"))
		})
}

// collectionIDByName maps a collection's name, as the sheet shows it, to its
// ID.
func collectionIDByName(collections []localstore.Collection, name string) string {
	for _, collection := range collections {
		if collection.Name == name {
			return collection.ID
		}
	}
	return ""
}

// deleteActiveCollection deletes the collection the list is filtered by; its
// assets stay in the library.
func (a *App) deleteActiveCollection() {
	collection := a.activeCollection()
	if collection == nil {
		return
	}
	id := collection.ID
	name := collection.Name
	count := collection.Count
	a.ask("Delete collection?",
		fmt.Sprintf("Delete %q? Its %s will stay in your library.",
			name, plural(count, "asset", "assets")),
		"Delete collection", "Collection deleted", true,
		func(ctx context.Context) error {
			if err := a.api.DeleteCollection(ctx, id); err != nil {
				return err
			}
			a.post(func() { a.showSection("all") })
			return nil
		})
}
