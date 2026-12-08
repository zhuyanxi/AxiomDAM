package nativeui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/axiomdam/axiomdam/desktop/localstore"
)

var (
	// inspectorPaneOverlay covers the panel's body while an asset loads or
	// when it could not be loaded.
	inspectorPaneOverlay = s.Of(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
		s.Padding(16), s.Gap(8), s.Align(s.Center), s.Justify(s.Center), s.Background(s.Palette.Surface))
)

// inspectorPane is the asset detail panel at the right of the window: the
// preview, the metadata form, the version history and the relationships of
// the selected asset.
func (a *App) inspectorPane() {
	// The tab chosen outlives the body, so making another version current
	// keeps the history in sight; choosing another asset starts on Details.
	tabs := ui.NewSignal(0)
	ui.Watch(a.selectedID.Get, func(id, previous string) {
		if id != previous {
			tabs.Set(0)
		}
	})
	ui.Column().Style(stylePanel).Hidden(func() bool { return !a.inspectorOpen.Get() }).Children(func() {
		a.inspectorHeader()
		ui.Box().Style(s.Of(s.Grow(1), s.MinHeight(0), s.Position(s.Relative))).Children(func() {
			ui.ScrollView().Style(stylePanelBody).Children(func() {
				// The body is made fresh for another asset; its form state
				// lives in that body.
				ui.DynamicOn(a.inspectorKey, func(_ string) {
					if asset := a.detail.Peek(); asset != nil {
						a.inspectorBody(*asset, tabs)
					}
				})
			})
			ui.Show(func() bool { return a.detailLoading.Get() }, a.inspectorLoading)
			ui.Show(func() bool { return a.detailErr.Get() != "" }, a.inspectorLoadFailed)
			// Actions elsewhere (trashing, restoring, favoriting) change the
			// selected asset behind the panel: load it again so the header and
			// the tabs stay honest.
			ui.Watch(a.revision.Get, func(_, _ int) {
				if a.selectedID.Peek() != "" {
					a.loadDetail()
				}
			})
		})
	})
}

// inspectorKey identifies what the inspector body is built for: the selected
// asset. It is made anew for another asset only, so a metadata draft survives
// a new version becoming current; the preview and the file facts follow the
// current version on their own.
func (a *App) inspectorKey() string {
	asset := a.detail.Get()
	if asset == nil {
		return a.selectedID.Get()
	}
	return a.selectedID.Get() + "|" + asset.ID
}

// inspectorVersionKey identifies the selected asset's current version, for the
// parts of the panel that show the file itself.
func (a *App) inspectorVersionKey() string {
	asset := a.detail.Get()
	if asset == nil {
		return ""
	}
	return asset.ID + "|" + asset.CurrentVersion.ID
}

// inspectorHeader is the panel's heading: its title, the actions on the asset
// and the way out.
func (a *App) inspectorHeader() {
	ui.Row().Style(stylePanelHead).Children(func() {
		sizedIcon(iconInfo, 16).Style(s.TextColor(s.Palette.TextMuted))
		ui.Text("Asset details").Style(styleBold)
		ui.Spacer()
		ui.Show(func() bool { return a.detail.Get() != nil }, func() {
			download := ui.Button("").Label("Download original").Tooltip("Download original")
			download.Disabled(a.inspectorAssetTrashed).OnClick(func() {
				if asset := a.detail.Peek(); asset != nil {
					a.saveAsset(*asset)
				}
			})
			download.Children(func() { sizedIcon(iconDownload, 16) })
			ui.Show(a.inspectorAssetTrashed, func() {
				restore := ui.Button("").Label("Restore asset").Tooltip("Restore asset")
				restore.OnClick(func() {
					if asset := a.detail.Peek(); asset != nil {
						a.restoreAsset(*asset)
					}
				})
				restore.Children(func() { sizedIcon(iconRefresh, 16) })
			}, func() {
				trash := ui.Button("").Label("Move to trash").Tooltip("Move to trash")
				trash.OnClick(func() {
					if asset := a.detail.Peek(); asset != nil {
						a.trashAsset(*asset)
					}
				})
				trash.Children(func() { sizedIcon(iconTrash, 16) })
			})
		})
		close := ui.Button("").Label("Close inspector").Tooltip("Close")
		close.OnClick(func() { a.closeInspector() })
		close.Children(func() { sizedIcon(iconX, 16) })
	})
}

// inspectorLoading fills the panel body while the selected asset loads.
func (a *App) inspectorLoading() {
	ui.Row().Style(inspectorPaneOverlay).Children(func() {
		ui.Spinner()
		ui.Text("Loading asset…").Style(styleMuted)
	})
}

// inspectorLoadFailed fills the panel body when the selected asset could not
// be loaded.
func (a *App) inspectorLoadFailed() {
	ui.Column().Style(inspectorPaneOverlay).Children(func() {
		ui.Text("The asset could not be loaded").Style(styleBold)
		ui.Text(func() string { return a.detailErr.Get() }).Style(styleSmallMuted)
		ui.Button("Retry").OnClick(func() { a.loadDetail() })
	})
}

// inspectorBody is everything under the panel's header: the preview, the tab
// bar and the three tabs. Only the chosen tab shows; the others stay mounted
// so a form draft survives a look at the version history.
func (a *App) inspectorBody(asset localstore.Asset, tab *ui.Signal[int]) {
	// The preview follows the current version, and is made anew when another
	// version becomes current.
	ui.DynamicOn(a.inspectorVersionKey, func(_ string) {
		if current := a.detail.Peek(); current != nil {
			a.inspectorPreview(*current)
		}
	})
	ui.Segmented(tab, "Details", "Versions", "Relations").FillEqually().Label("Asset inspector tabs")
	ui.Box().Children(func() {
		a.inspectorDetails(asset).Hidden(func() bool { return tab.Get() != 0 })
		a.versionsTab(asset).Hidden(func() bool { return tab.Get() != 1 })
		a.relationsTab(asset).Hidden(func() bool { return tab.Get() != 2 })
	})
}

// inspectorAssetTrashed reports whether the selected asset is in the trash.
func (a *App) inspectorAssetTrashed() bool {
	detail := a.detail.Get()
	return detail == nil || detail.DeletedAt != nil
}

// --- the Details tab ------------------------------------------------------

// inspectorFieldDraft is one editable custom field: its name and its value as
// signals, so its row follows what the user types.
type inspectorFieldDraft struct {
	ID    int
	Key   *ui.Signal[string]
	Value *ui.Signal[string]
}

// inspectorDraft is the editable state of the Details tab of one asset. It is
// made once per asset and version by the DynamicOn that builds the body, so
// the form starts from the asset again for each of them.
type inspectorDraft struct {
	app   *App
	asset localstore.Asset

	title       *ui.Signal[string]
	description *ui.Signal[string]
	favorite    *ui.Signal[bool]
	tags        *ui.Signal[[]string]
	fields      *ui.Signal[[]inspectorFieldDraft]
	fieldSeq    int

	collectionNames []localstore.Collection
	collections     map[string]*ui.Signal[bool]

	baseline            *ui.Signal[localstore.Metadata]
	baselineCollections *ui.Signal[map[string]bool]

	saving  *ui.Signal[bool]
	saveErr *ui.Signal[string]
	dirty   *ui.Memo[bool]

	// synced is the identity of the asset the form last followed, so that a
	// reload of the same values does not reset what the user typed.
	synced string
}

// newInspectorDraft makes the editable state of the Details tab of asset, and
// follows the inspector's copy of the asset when it changes, as long as the
// form holds no unsaved edits.
func newInspectorDraft(a *App, asset localstore.Asset) *inspectorDraft {
	d := &inspectorDraft{app: a, asset: asset}

	d.title = ui.NewSignal(asset.Title)
	d.description = ui.NewSignal(asset.Description)
	d.favorite = ui.NewSignal(asset.Favorite)
	d.tags = ui.NewSignalFunc(append([]string(nil), asset.Tags...), slices.Equal)
	d.fields = ui.NewSignalFunc(inspectorFieldDrafts(asset.Fields), nil)
	d.fieldSeq = len(d.fields.Peek())

	collections := map[string]bool{}
	d.collections = map[string]*ui.Signal[bool]{}
	for _, collection := range asset.Collections {
		d.collections[collection.ID] = ui.NewSignal(true)
		collections[collection.ID] = true
		d.collectionNames = append(d.collectionNames, collection)
	}
	for _, collection := range a.library.Peek().Collections {
		if _, ok := d.collections[collection.ID]; ok {
			continue
		}
		d.collections[collection.ID] = ui.NewSignal(false)
		d.collectionNames = append(d.collectionNames, collection)
	}

	d.baseline = ui.NewSignalFunc(metadataOf(asset), nil)
	d.baselineCollections = ui.NewSignalFunc(collections, nil)
	d.saving = ui.NewSignal(false)
	d.saveErr = ui.NewSignal("")
	d.dirty = ui.NewMemo(d.computeDirty)

	d.synced = inspectorAssetKey(asset)
	ui.Watch(func() string {
		current := a.detail.Get()
		if current == nil {
			return ""
		}
		return inspectorAssetKey(*current)
	}, func(key, _ string) {
		if key == "" || key == d.synced {
			return
		}
		d.synced = key
		if d.dirty.Peek() {
			// The user has edits in flight: they keep them.
			return
		}
		if current := a.detail.Peek(); current != nil && current.ID == d.asset.ID {
			d.reload(*current)
		}
	})
	return d
}

// inspectorAssetKey identifies an asset's editable state and current version.
func inspectorAssetKey(asset localstore.Asset) string {
	return fmt.Sprintf("%s|%s|%d|%d", asset.ID, asset.CurrentVersion.ID,
		asset.UpdatedAt.UnixNano(), asset.CreatedAt.UnixNano())
}

// reload starts the form again from asset, baseline included.
func (d *inspectorDraft) reload(asset localstore.Asset) {
	d.asset = asset
	d.title.Set(asset.Title)
	d.description.Set(asset.Description)
	d.favorite.Set(asset.Favorite)
	d.tags.Set(append([]string(nil), asset.Tags...))
	drafts := inspectorFieldDrafts(asset.Fields)
	d.fields.Set(drafts)
	d.fieldSeq = len(drafts)
	membership := map[string]bool{}
	for _, collection := range asset.Collections {
		membership[collection.ID] = true
	}
	for id, chosen := range d.collections {
		chosen.Set(membership[id])
	}
	d.baseline.Set(metadataOf(asset))
	d.baselineCollections.Set(membership)
}

// computeDirty reports whether the form holds edits the asset does not: it
// reads everything the form edits, so the Save button follows the draft.
func (d *inspectorDraft) computeDirty() bool {
	return !inspectorMetadataEqual(d.trackedMetadata(), d.baseline.Get()) ||
		!maps.Equal(d.trackedCollections(), d.baselineCollections.Get())
}

// trackedMetadata builds the metadata the form holds, reading each signal so
// that the dirty memo follows it.
func (d *inspectorDraft) trackedMetadata() localstore.Metadata {
	metadata := localstore.Metadata{
		Title:       strings.TrimSpace(d.title.Get()),
		Description: d.description.Get(),
		Favorite:    d.favorite.Get(),
		Tags:        append([]string(nil), d.tags.Get()...),
		Fields:      map[string]string{},
	}
	for _, field := range d.fields.Get() {
		key := strings.TrimSpace(field.Key.Get())
		if key == "" {
			continue
		}
		metadata.Fields[key] = field.Value.Get()
	}
	return metadata
}

// trackedCollections returns the collections the form has chosen.
func (d *inspectorDraft) trackedCollections() map[string]bool {
	chosen := make(map[string]bool, len(d.collections))
	for id, on := range d.collections {
		if on.Get() {
			chosen[id] = true
		}
	}
	return chosen
}

// inspectorMetadataEqual compares two metadata values for the dirty check.
func inspectorMetadataEqual(left, right localstore.Metadata) bool {
	return left.Title == right.Title && left.Description == right.Description &&
		left.Favorite == right.Favorite && slices.Equal(left.Tags, right.Tags) &&
		maps.Equal(left.Fields, right.Fields)
}

// inspectorFieldDrafts makes editable rows out of the custom fields of an
// asset, in the order of their keys.
func inspectorFieldDrafts(fields map[string]string) []inspectorFieldDraft {
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	drafts := make([]inspectorFieldDraft, 0, len(keys))
	for index, key := range keys {
		drafts = append(drafts, inspectorFieldDraft{
			ID:    index,
			Key:   ui.NewSignal(key),
			Value: ui.NewSignal(fields[key]),
		})
	}
	return drafts
}

// trashed reports whether the asset is in the trash, following the inspector's
// copy of it.
func (d *inspectorDraft) trashed() bool {
	return d.app.inspectorAssetTrashed()
}

// metadata builds the metadata to save, from what the form holds now, and the
// validation the adapter would do, so a bad draft is reported in place before
// the write starts.
func (d *inspectorDraft) metadata() (localstore.Metadata, error) {
	metadata := localstore.Metadata{
		Title:       strings.TrimSpace(d.title.Peek()),
		Description: d.description.Peek(),
		Favorite:    d.favorite.Peek(),
		Tags:        append([]string(nil), d.tags.Peek()...),
		Fields:      map[string]string{},
	}
	if length := utf8.RuneCountInString(metadata.Title); length < 1 || length > 240 {
		return metadata, errors.New("the title must contain 1 to 240 characters")
	}
	if utf8.RuneCountInString(metadata.Description) > 10000 {
		return metadata, errors.New("the description can be at most 10000 characters")
	}
	seen := make(map[string]bool, len(d.fields.Peek()))
	for _, field := range d.fields.Peek() {
		key := strings.TrimSpace(field.Key.Peek())
		value := field.Value.Peek()
		if key == "" {
			if strings.TrimSpace(value) != "" {
				return metadata, errors.New("every custom field needs a name")
			}
			continue
		}
		if utf8.RuneCountInString(key) > 64 {
			return metadata, fmt.Errorf("the custom field %q has a name longer than 64 characters", key)
		}
		if utf8.RuneCountInString(value) > 1000 {
			return metadata, fmt.Errorf("the custom field %q has a value longer than 1000 characters", key)
		}
		if seen[key] {
			return metadata, fmt.Errorf("the custom field %q is used twice", key)
		}
		seen[key] = true
		metadata.Fields[key] = value
	}
	if len(metadata.Fields) > 30 {
		return metadata, errors.New("at most 30 custom fields are allowed")
	}
	if len(metadata.Tags) > 30 {
		return metadata, errors.New("at most 30 tags are allowed")
	}
	tags := make([]string, 0, len(metadata.Tags))
	for _, tag := range metadata.Tags {
		tag = strings.TrimSpace(tag)
		if length := utf8.RuneCountInString(tag); length < 1 || length > 64 {
			return metadata, errors.New("tags must contain 1 to 64 characters")
		}
		if !slices.Contains(tags, tag) {
			tags = append(tags, tag)
		}
	}
	metadata.Tags = tags
	return metadata, nil
}

// chosenCollections returns the ids of the collections the form has chosen.
func (d *inspectorDraft) chosenCollections() []string {
	ids := make([]string, 0, len(d.collectionNames))
	for _, collection := range d.collectionNames {
		if on := d.collections[collection.ID]; on != nil && on.Peek() {
			ids = append(ids, collection.ID)
		}
	}
	return ids
}

// save writes the draft: the metadata first, then the collections. When the
// metadata was saved and the collections were not, the saved metadata stays
// and the error says what failed.
func (d *inspectorDraft) save() {
	if d.saving.Peek() || d.trashed() {
		return
	}
	metadata, err := d.metadata()
	if err != nil {
		d.saveErr.Set(err.Error())
		return
	}
	collectionIDs := d.chosenCollections()
	assetID := d.asset.ID
	app := d.app
	d.saveErr.Set("")
	d.saving.Set(true)
	runAsync(app,
		func() (*localstore.Asset, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			updated, err := app.api.UpdateAsset(ctx, assetID, metadata)
			if err != nil {
				return nil, err
			}
			if _, err := app.api.SetCollections(ctx, assetID, collectionIDs); err != nil {
				return &updated, fmt.Errorf("the metadata was saved, but the collections could not be: %w", err)
			}
			return &updated, nil
		},
		func(updated *localstore.Asset, err error) {
			d.saving.Set(false)
			if updated != nil {
				app.applyAsset(updated)
				d.baseline.Set(metadataOf(*updated))
				if err == nil {
					d.baselineCollections.Set(inspectorIDSet(collectionIDs))
				}
			}
			if err != nil {
				d.saveErr.Set(err.Error())
				app.refresh()
				return
			}
			app.refresh()
			app.notify("Changes saved")
		})
}

// inspectorIDSet turns ids into the membership map the baseline keeps.
func inspectorIDSet(ids []string) map[string]bool {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

// inspectorDetails is the Details tab: the editable metadata, the collections,
// the save action, the file's facts and the trash action.
func (a *App) inspectorDetails(asset localstore.Asset) ui.Element {
	draft := newInspectorDraft(a, asset)
	return ui.Column().Style(s.Of(s.Gap(12), s.Padding(0, 0, 10))).Children(func() {
		ui.Show(draft.trashed, func() {
			ui.Row().Style(styleBannerWarn).Children(func() {
				sizedIcon(iconInfo, 15).Style(s.TextColor(s.Palette.Warning))
				ui.Text("This asset is in the trash. Restore it to change it again.").Style(s.Of(styleSmall, s.Grow(1)))
				ui.Button("Restore asset").OnClick(func() {
					if current := a.detail.Peek(); current != nil {
						a.restoreAsset(*current)
					}
				})
			})
		})
		fieldColumn("Title", func() {
			ui.TextInput(draft.title).MaxLength(240).Placeholder("Untitled asset").Label("Title")
		})
		fieldColumn("Description", func() {
			ui.TextArea(draft.description).MaxLength(10000).
				Placeholder("What is this asset for?").Label("Description")
		})
		ui.Checkbox(draft.favorite, "Favorite")
		fieldColumn("Tags", func() {
			ui.TokenField(draft.tags, func() []string { return inspectorTagNames(a.library.Peek().Library) }).
				Label("Tags").Placeholder("Add a tag…")
		})
		fieldColumn("Custom fields", draft.fieldEditor)
		fieldColumn("Collections", draft.collectionsEditor)
		errorLine(draft.saveErr)
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			save := ui.PrimaryButton(func() string {
				if draft.saving.Get() {
					return "Saving…"
				}
				return "Save changes"
			})
			save.Disabled(func() bool { return draft.saving.Get() || draft.trashed() || !draft.dirty.Get() })
			save.OnClick(draft.save)
			ui.Text(func() string {
				if draft.dirty.Get() {
					return "Unsaved changes"
				}
				return ""
			}).Style(styleSmallMuted)
		})
		ui.Divider()
		// The facts are the current version's, and follow a version becoming
		// current without remaking the form above them.
		ui.DynamicOn(a.inspectorVersionKey, func(_ string) {
			if current := a.detail.Peek(); current != nil {
				a.inspectorFileFacts(*current)
			}
		})
		ui.Show(func() bool { detail := a.detail.Get(); return detail != nil && detail.DeletedAt == nil }, func() {
			ui.Row().Children(func() {
				trash := ui.Button("Move to trash")
				trash.OnClick(func() {
					if current := a.detail.Peek(); current != nil {
						a.trashAsset(*current)
					}
				})
			})
		})
	})
}

// fieldEditor edits the custom fields: a row for each field and a button to add
// one, up to the 30 the library allows.
func (d *inspectorDraft) fieldEditor() {
	ui.Column().Style(s.Gap(6)).Children(func() {
		ui.For(d.fields, func(field inspectorFieldDraft) int { return field.ID }, func(field inspectorFieldDraft) {
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.TextInput(field.Key).MaxLength(64).Placeholder("Field name").Label("Custom field name").Style(s.Grow(1))
				ui.TextInput(field.Value).MaxLength(1000).Placeholder("Value").Label("Custom field value").Style(s.Grow(1))
				remove := ui.Button("").Label("Remove custom field").Tooltip("Remove field")
				remove.OnClick(func() {
					d.fields.Update(func(list []inspectorFieldDraft) []inspectorFieldDraft {
						return slices.DeleteFunc(slices.Clone(list), func(candidate inspectorFieldDraft) bool {
							return candidate.ID == field.ID
						})
					})
				})
				remove.Children(func() { sizedIcon(iconX, 14) })
			})
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			add := ui.Button("Add field")
			add.Disabled(func() bool { return len(d.fields.Get()) >= 30 })
			add.OnClick(func() {
				// The row's own state, made here and owned by the For row that
				// shows it; the list signal carries it to the row.
				field := inspectorFieldDraft{ID: d.fieldSeq, Key: ui.NewSignal(""), Value: ui.NewSignal("")}
				d.fieldSeq++
				d.fields.Update(func(list []inspectorFieldDraft) []inspectorFieldDraft {
					return append(list, field)
				})
			})
			ui.Text(func() string { return fmt.Sprintf("%d of 30", len(d.fields.Get())) }).Style(styleSmallMuted)
		})
	})
}

// collectionsEditor edits the asset's collections: a check box for each of the
// library's collections.
func (d *inspectorDraft) collectionsEditor() {
	if len(d.collectionNames) == 0 {
		ui.Text("No collections yet. Create one from the sidebar to group assets.").Style(styleSmallMuted)
		return
	}
	ui.Column().Style(s.Gap(4)).Children(func() {
		for _, collection := range d.collectionNames {
			ui.Checkbox(d.collections[collection.ID], collection.Name)
		}
	})
}

// inspectorFileFacts shows what the file is: its name, type, size, dates and
// checksum.
func (a *App) inspectorFileFacts(asset localstore.Asset) {
	version := asset.CurrentVersion
	ui.Text("File information").Style(styleFieldLabel)
	ui.Column().Style(s.Gap(4)).Children(func() {
		inspectorFact("Filename", version.Filename)
		inspectorFact("MIME type", version.MIMEType)
		inspectorFact("Size", formatBytes(version.Size))
		if version.Width > 0 && version.Height > 0 {
			inspectorFact("Dimensions", fmt.Sprintf("%d × %d", version.Width, version.Height))
		}
		inspectorFact("Imported", formatDate(asset.CreatedAt))
		inspectorFact("Updated", formatDate(asset.UpdatedAt))
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("SHA-256").Style(s.Of(styleSmallMuted, s.Width(86), s.NoShrink(true)))
			ui.Text(shortHash(version.SHA256)).Style(s.Of(styleMono, s.Grow(1), s.SingleLine(true)))
			copy := ui.Button("Copy").Label("Copy SHA-256")
			copy.Disabled(version.SHA256 == "")
			copy.OnClick(func() {
				ui.Current().WriteClipboard(version.SHA256)
				a.notify("Checksum copied")
			})
		})
	})
}

// inspectorFact is one labelled fact of the file information.
func inspectorFact(label, value string) ui.Element {
	return ui.Row().Style(s.Align(s.Start), s.Gap(8)).Children(func() {
		ui.Text(label).Style(s.Of(styleSmallMuted, s.Width(86), s.NoShrink(true)))
		ui.Text(value).Style(s.Of(styleSmall, s.Grow(1)))
	})
}

// inspectorTagNames lists the tag names of the library, for the tag field's
// suggestions.
func inspectorTagNames(library localstore.Library) []string {
	names := make([]string, 0, len(library.Tags))
	for _, tag := range library.Tags {
		names = append(names, tag.Name)
	}
	return names
}
