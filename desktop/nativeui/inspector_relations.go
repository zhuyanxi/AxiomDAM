package nativeui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/axiomdam/axiomdam/desktop/localstore"
)

// relationsKindLabels are the relationship kinds the form offers, in the order
// of the ids in relationsKindIDs.
var relationsKindLabels = []string{"Derived from", "Used in"}

// relationsKindIDs maps a kind label back to the kind the data layer stores.
var relationsKindIDs = []string{"derived_from", "used_in"}

// relationsKindLabel names a relationship kind for the list.
func relationsKindLabel(kind string) string {
	for index, id := range relationsKindIDs {
		if id == kind {
			return relationsKindLabels[index]
		}
	}
	return kind
}

// relationsKindID turns the form's kind label into the stored kind.
func relationsKindID(label string) string {
	for index, name := range relationsKindLabels {
		if name == label {
			return relationsKindIDs[index]
		}
	}
	return relationsKindIDs[0]
}

// relationsTab is the Relations tab: the relationships the asset takes part
// in, with the ways to open and remove them, and the form that adds one.
func (a *App) relationsTab(asset localstore.Asset) ui.Element {
	window := ui.Current()

	relations := ui.NewSignalFunc[[]localstore.Relation](nil, nil)
	relationsErr := ui.NewSignal("")
	loading := ui.NewSignal(true)
	reload := ui.NewSignal(0)
	actionErr := ui.NewSignal("")
	adding := ui.NewSignal(false)

	kind := ui.NewSignal(relationsKindLabels[0])
	query := ui.NewSignal("")
	target := ui.NewSignal("")
	candidateItems := ui.NewSignalFunc[[]localstore.Asset](nil, nil)
	candidateLabels := ui.NewSignalFunc[[]string](nil, nil)
	searchErr := ui.NewSignal("")
	searching := ui.NewSignal(false)

	ui.Watch(func() string {
		current := a.detail.Get()
		if current == nil {
			return ""
		}
		return current.ID + "|" + fmt.Sprint(reload.Get())
	}, func(key, _ string) {
		if key == "" {
			relations.Set(nil)
			loading.Set(false)
			return
		}
		loading.Set(true)
		runAsync(a,
			func() ([]localstore.Relation, error) {
				ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
				defer cancel()
				return a.api.Relations(ctx, asset.ID)
			},
			func(list []localstore.Relation, err error) {
				if current := a.detail.Peek(); current == nil || current.ID != asset.ID {
					return
				}
				loading.Set(false)
				if err != nil {
					relationsErr.Set(err.Error())
					return
				}
				relationsErr.Set("")
				relations.Set(list)
			})
	})

	// Typing in the search waits a moment, then looks the candidates up off
	// the main thread. A slower answer for older text is dropped.
	var cancelSearch func()
	queryGen := 0
	ui.Watch(query.Get, func(value, _ string) {
		if cancelSearch != nil {
			cancelSearch()
			cancelSearch = nil
		}
		queryGen++
		gen := queryGen
		needle := strings.TrimSpace(value)
		if needle == "" {
			candidateItems.Set(nil)
			candidateLabels.Set(nil)
			searchErr.Set("")
			searching.Set(false)
			target.Set("")
			return
		}
		searching.Set(true)
		cancelSearch = window.After(searchPause, func() {
			runAsync(a,
				func() ([]localstore.Asset, error) {
					ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
					defer cancel()
					page, err := a.api.ListAssets(ctx, localstore.Filter{
						Query: needle,
						Sort:  "name",
						Limit: 20,
					})
					return page.Items, err
				},
				func(found []localstore.Asset, err error) {
					if gen != queryGen {
						return
					}
					searching.Set(false)
					if err != nil {
						searchErr.Set(err.Error())
						return
					}
					searchErr.Set("")
					items := make([]localstore.Asset, 0, len(found))
					labels := make([]string, 0, len(found))
					seen := make(map[string]bool, len(found))
					for _, item := range found {
						if item.ID == asset.ID {
							continue
						}
						label := assetTitle(item.Title, item.CurrentVersion.Filename)
						if seen[label] {
							label += " (" + item.CurrentVersion.Filename + ")"
						}
						seen[label] = true
						items = append(items, item)
						labels = append(labels, label)
					}
					candidateItems.Set(items)
					candidateLabels.Set(labels)
					if !slices.Contains(labels, target.Peek()) {
						target.Set("")
					}
				})
		})
	})

	return ui.Column().Style(s.Of(s.Gap(10), s.Padding(0, 0, 10))).Children(func() {
		ui.Text(func() string {
			return plural(len(relations.Get()), "relationship", "relationships")
		}).Style(styleSmallMuted)
		errorLine(relationsErr)
		ui.Show(func() bool { return loading.Get() }, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Spinner()
				ui.Text("Loading relationships…").Style(styleMuted)
			})
		})
		ui.Show(func() bool { return !loading.Get() && len(relations.Get()) == 0 }, func() {
			ui.Text("No relationships yet").Style(styleSmallMuted)
		})
		ui.For(relations, func(relation localstore.Relation) string { return relation.ID }, func(relation localstore.Relation) {
			a.relationRow(asset, relation, actionErr, reload)
		})
		ui.Divider()
		ui.Text("Add relationship").Style(styleFieldLabel)
		fieldColumn("Relationship", func() {
			ui.Select(kind, relationsKindLabels).Label("Relationship")
		})
		fieldColumn("Related asset", func() {
			ui.SearchField(query).Placeholder("Search assets").Label("Find related asset")
		})
		errorLine(searchErr)
		ui.Show(func() bool { return searching.Get() }, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Spinner()
				ui.Text("Searching…").Style(styleSmallMuted)
			})
		})
		ui.Show(func() bool { return len(candidateLabels.Get()) > 0 }, func() {
			ui.Select(target, candidateLabels).Label("Related asset")
		})
		ui.Show(func() bool {
			return !searching.Get() && searchErr.Get() == "" && strings.TrimSpace(query.Get()) != "" &&
				len(candidateLabels.Get()) == 0
		}, func() {
			ui.Text("No assets match that search").Style(styleSmallMuted)
		})
		errorLine(actionErr)
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			add := ui.Button("Add relationship")
			add.Disabled(func() bool {
				return adding.Get() || a.inspectorAssetTrashed() || target.Get() == ""
			})
			add.OnClick(func() {
				labels := candidateLabels.Peek()
				items := candidateItems.Peek()
				index := slices.Index(labels, target.Peek())
				if index < 0 || index >= len(items) {
					actionErr.Set("Choose an asset to relate to")
					return
				}
				related := items[index]
				kindID := relationsKindID(kind.Peek())
				adding.Set(true)
				actionErr.Set("")
				runAsync(a,
					func() (localstore.Relation, error) {
						ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
						defer cancel()
						return a.api.CreateRelation(ctx, asset.ID, related.ID, kindID)
					},
					func(_ localstore.Relation, err error) {
						adding.Set(false)
						if err != nil {
							actionErr.Set(err.Error())
							return
						}
						actionErr.Set("")
						query.Set("")
						target.Set("")
						reload.Update(func(value int) int { return value + 1 })
						a.notify("Relationship added")
					})
			})
		})
	})
}

// relationRow is one relationship: its kind and the other asset, with the
// actions to open it and to remove the relationship.
func (a *App) relationRow(asset localstore.Asset, relation localstore.Relation, failure *ui.Signal[string], reload *ui.Signal[int]) {
	relatedID, relatedTitle := relationsRelated(asset.ID, relation)
	ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Padding(6, 0)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
			ui.Text(relationsKindLabel(relation.Kind)).Style(styleSmallMuted)
			ui.Text(relatedTitle).Style(s.Of(styleSmall, s.SingleLine(true)))
		})
		open := ui.Button("Open")
		open.OnClick(func() { a.openAsset(relatedID) })
		remove := ui.Button("").Label("Remove relationship").Tooltip("Remove relationship")
		remove.Disabled(a.inspectorAssetTrashed)
		remove.OnClick(func() { a.removeRelation(asset.ID, relation.ID, failure, reload) })
		remove.Children(func() { sizedIcon(iconX, 14) })
	})
}

// relationsRelated returns the other asset of a relationship and its title, as
// the list shows it.
func relationsRelated(assetID string, relation localstore.Relation) (string, string) {
	relatedID, title := relation.TargetID, relation.TargetTitle
	if relation.SourceID == assetID {
		relatedID, title = relation.TargetID, relation.TargetTitle
	} else if relation.TargetID == assetID {
		relatedID, title = relation.SourceID, relation.SourceTitle
	}
	if strings.TrimSpace(title) == "" {
		title = relatedID
	}
	return relatedID, title
}

// removeRelation removes a relationship of an asset and reloads the list.
func (a *App) removeRelation(assetID, relationID string, failure *ui.Signal[string], reload *ui.Signal[int]) {
	runAsync(a,
		func() (struct{}, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			return struct{}{}, a.api.RemoveRelation(ctx, assetID, relationID)
		},
		func(_ struct{}, err error) {
			if err != nil {
				failure.Set(err.Error())
				return
			}
			failure.Set("")
			reload.Update(func(value int) int { return value + 1 })
			a.notify("Relationship removed")
		})
}
