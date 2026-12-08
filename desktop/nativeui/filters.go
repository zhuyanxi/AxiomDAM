package nativeui

import (
	"fmt"
	"maps"
	"sort"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/axiomdam/axiomdam/desktop/localstore"
)

const (
	// filterFieldLimit is how many custom field filters the editor allows.
	filterFieldLimit = 10
	// filterTagLimit is how many tags the tag menu lists.
	filterTagLimit = 12
	// filterDateLength is the length of the dates the date filters take.
	filterDateLength = len("2006-01-02")
)

// The toolbar's look and its own icons; theme.go keeps the shared ones.
var (
	styleFilterButton = s.Of(s.Padding(3, 10), s.Radius(8), s.FontSize(12))
	styleFilterPanel  = s.Of(s.Padding(8, 20, 12), s.Background(s.Palette.Surface),
		s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(s.Palette.Border))
	styleFilterLine = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8))

	filterIconCalendar = icon(`<rect x="3" y="4" width="18" height="18" rx="2"/><path d="M16 2v4M8 2v4M3 10h18"/>`)
	filterIconFields   = icon(`<path d="M4 21v-7M4 10V3M12 21v-9M12 8V3M20 21v-5M20 12V3"/><path d="M1 14h6M9 8h6M17 16h6"/>`)
)

// filtersBar is the toolbar above the list: the file type, tag, custom field
// and date filters, the order of the assets and the grid/list switch, with
// the panels the custom field and date toggles open below it.
func (a *App) filtersBar() {
	ui.Column().Style(s.Of(s.Direction(s.Vertical))).Children(func() {
		ui.Row().Style(styleFilters).Children(func() {
			a.filterKindPicker()
			a.filterTagPicker()
			a.filterFieldsToggle()
			a.filterDateToggle()
			a.filterSortPicker()
			ui.Show(func() bool { return a.filterSet() }, func() {
				ui.Button("Clear filters").Style(styleFilterButton).OnClick(func() { a.clearFilters() })
			})
			ui.Spacer()
			ui.Button("Grid").Style(styleFilterButton).Disabled(func() bool { return a.layout.Get() == "grid" }).
				OnClick(func() { a.layout.Set("grid") })
			ui.Button("List").Style(styleFilterButton).Disabled(func() bool { return a.layout.Get() == "list" }).
				OnClick(func() { a.layout.Set("list") })
		})
		ui.Show(func() bool { return a.fieldsOpen.Get() }, a.filterFieldsPanel)
		ui.Show(func() bool { return a.dateOpen.Get() }, a.filterDatePanel)
	})
}

// filterSet reports whether any filter besides the section is set, reading
// the signals so that the toolbar follows them; filtersActive reads them
// untracked, for handlers.
func (a *App) filterSet() bool {
	return a.search.Get() != "" || a.query.Get() != "" || a.kind.Get() != "" ||
		a.tag.Get() != "" || a.collection.Get() != "" || a.after.Get() != "" ||
		a.before.Get() != "" || len(a.fields.Get()) > 0
}

// --- file type, tag and order pickers -------------------------------------

// filterKindPicker is the toolbar's file type menu, with the kinds and their
// counts from the library summary.
func (a *App) filterKindPicker() {
	ui.Button(func() string {
		if kind := a.kind.Get(); kind != "" {
			return "Format: " + kindLabel(kind)
		}
		return "All formats"
	}).Menu(func(menu *ui.Menu) {
		menu.Item("All formats").Checked(a.kind.Peek() == "").OnClick(func() { a.filterKind("") })
		menu.Separator()
		counts := a.library.Peek().Kinds
		for _, option := range Kinds {
			kind := option
			menu.Item(fmt.Sprintf("%s (%d)", kind.Label, counts[kind.ID])).
				Checked(a.kind.Peek() == kind.ID).
				OnClick(func() { a.filterKind(kind.ID) })
		}
	}).Tooltip("Filter by file type").Style(styleFilterButton)
}

// filterTagPicker is the toolbar's tag menu: the busiest tags with their
// counts, and a way back to every tag.
func (a *App) filterTagPicker() {
	ui.Button(func() string {
		if tag := a.tag.Get(); tag != "" {
			return "Tag: " + tag
		}
		return "All tags"
	}).Menu(func(menu *ui.Menu) {
		menu.Item("All tags").Checked(a.tag.Peek() == "").OnClick(func() { a.filterTag("") })
		if tags := a.filterTagEntries(); len(tags) > 0 {
			menu.Separator()
			for _, entry := range tags {
				tag := entry
				label := tag.Name
				if tag.Count > 0 {
					label = fmt.Sprintf("%s (%d)", tag.Name, tag.Count)
				}
				menu.Item(label).Checked(a.tag.Peek() == tag.Name).OnClick(func() { a.filterTag(tag.Name) })
			}
		}
	}).Tooltip("Filter by tag").Style(styleFilterButton)
}

// filterTagEntries returns the tags the menu lists: the busiest ones, and the
// chosen tag even when it is not among them.
func (a *App) filterTagEntries() []localstore.TagCount {
	library := a.library.Peek()
	tags := library.Tags[:min(len(library.Tags), filterTagLimit)]
	current := a.tag.Peek()
	if current == "" {
		return tags
	}
	for _, tag := range tags {
		if tag.Name == current {
			return tags
		}
	}
	for _, tag := range library.Tags {
		if tag.Name == current {
			return append(append([]localstore.TagCount(nil), tags...), tag)
		}
	}
	return append(append([]localstore.TagCount(nil), tags...), localstore.TagCount{Name: current})
}

// filterSortPicker is the toolbar's order menu.
func (a *App) filterSortPicker() {
	ui.Button(func() string { return "Sort: " + sortLabel(a.sort.Get()) }).Menu(func(menu *ui.Menu) {
		for _, option := range SortOptions {
			sortOption := option
			menu.Item(sortOption.Label).Checked(a.sort.Peek() == sortOption.ID).OnClick(func() {
				a.sort.Set(sortOption.ID)
				a.offset.Set(0)
				a.chosen.Clear()
			})
		}
	}).Tooltip("Sort assets").Style(styleFilterButton)
}

// --- custom field filters -------------------------------------------------

// filterFieldsToggle opens and closes the custom field filter editor.
func (a *App) filterFieldsToggle() {
	ui.Button("").Label("Filter by custom fields").Tooltip("Filter by custom fields").
		Style(styleFilterButton).
		OnClick(func() { a.fieldsOpen.Set(!a.fieldsOpen.Peek()) }).
		Children(func() {
			sizedIcon(filterIconFields, 14)
			ui.Text(func() string {
				if count := len(a.fields.Get()); count > 0 {
					return fmt.Sprintf("Fields (%d)", count)
				}
				return "Fields"
			})
		})
}

// filterFieldsPanel is the editor of the custom field filters: one key and
// value row per field, and the button that adds another.
func (a *App) filterFieldsPanel() {
	ui.Column().Style(s.Of(styleFilterPanel, s.Direction(s.Vertical), s.Gap(8))).Children(func() {
		ui.Row().Style(styleFilterLine).Children(func() {
			ui.Text("CUSTOM FIELD FILTERS").Style(styleEyebrow)
			ui.Spacer()
			ui.Button("Add field filter").Style(styleFilterButton).
				Disabled(func() bool { return !a.filterCanAddField() }).
				OnClick(func() { a.filterAddField() })
		})
		ui.For(func() []string {
			fields := a.fields.Get()
			keys := make([]string, 0, len(fields))
			for key := range fields {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			return keys
		}, func(key string) string { return key }, func(key string) { a.filterFieldRow(key) })
		ui.Show(func() bool {
			return len(a.fields.Get()) == 0 && len(a.library.Get().FieldFacets) == 0
		}, func() {
			ui.Text("This library has no custom fields to filter by yet.").Style(styleSmallMuted)
		})
	})
}

// filterCanAddField reports whether another field filter can be added: there
// are unused facets with values, and fewer than the limit are set.
func (a *App) filterCanAddField() bool {
	fields := a.fields.Get()
	available := 0
	for _, facet := range a.library.Get().FieldFacets {
		if _, used := fields[facet.Key]; used || len(facet.Values) > 0 {
			available++
		}
	}
	return len(fields) < min(filterFieldLimit, available)
}

// filterAddField adds a filter for the first unused field facet, with its
// first value.
func (a *App) filterAddField() {
	fields := maps.Clone(a.fields.Peek())
	if fields == nil {
		fields = make(map[string]string, 1)
	}
	if len(fields) >= filterFieldLimit {
		a.notify(fmt.Sprintf("At most %d field filters apply at once", filterFieldLimit))
		return
	}
	for _, facet := range a.library.Peek().FieldFacets {
		if _, used := fields[facet.Key]; used || len(facet.Values) == 0 {
			continue
		}
		fields[facet.Key] = facet.Values[0].Value
		a.fields.Set(fields)
		a.fieldsOpen.Set(true)
		a.offset.Set(0)
		a.chosen.Clear()
		return
	}
	a.notify("All available fields are already filtered")
}

// filterFieldRow is one custom field filter: the field, its value with the
// library's suggestions, and the button that removes it.
func (a *App) filterFieldRow(key string) {
	value := ui.NewSignal(a.fields.Peek()[key])
	field := ui.NewSignal(key)
	// Typing a value filters the list, once it differs from what is set.
	ui.Watch(value.Get, func(next, _ string) {
		fields := maps.Clone(a.fields.Peek())
		if fields == nil {
			fields = make(map[string]string, 1)
		}
		if current, ok := fields[key]; ok && current == next {
			return
		}
		fields[key] = next
		a.fields.Set(fields)
		a.offset.Set(0)
		a.chosen.Clear()
	})
	// Choosing another field moves the filter to it, with its first value.
	ui.Watch(field.Get, func(next, previous string) {
		if next == previous {
			return
		}
		facet, ok := a.filterFacet(next)
		if !ok {
			return
		}
		fields := maps.Clone(a.fields.Peek())
		if fields == nil {
			fields = make(map[string]string, 1)
		}
		if _, used := fields[next]; used && next != previous {
			return
		}
		first := ""
		if len(facet.Values) > 0 {
			first = facet.Values[0].Value
		}
		delete(fields, previous)
		fields[next] = first
		a.fields.Set(fields)
		a.offset.Set(0)
		a.chosen.Clear()
	})
	ui.Row().Style(styleFilterLine).Children(func() {
		ui.Select(field, func() []string { return a.filterFieldKeys(key) }).
			Label("Custom field").Style(s.Width(150))
		ui.Autocomplete(value, func() []string { return a.filterFieldValues(key) }).
			Placeholder("Any value").MaxLength(1000).Label("Value for " + key).
			Style(s.Width(230))
		ui.Button("").Label("Remove field filter " + key).Tooltip("Remove field filter " + key).
			Style(styleToolbarButton).OnClick(func() { a.filterRemoveField(key) }).
			Children(func() { sizedIcon(iconX, 14) })
	})
}

// filterRemoveField removes the filter of a custom field.
func (a *App) filterRemoveField(key string) {
	fields := maps.Clone(a.fields.Peek())
	delete(fields, key)
	a.fields.Set(fields)
	a.offset.Set(0)
	a.chosen.Clear()
}

// filterFacet returns the library's facet of a custom field.
func (a *App) filterFacet(key string) (localstore.FieldFacet, bool) {
	for _, facet := range a.library.Peek().FieldFacets {
		if facet.Key == key {
			return facet, true
		}
	}
	return localstore.FieldFacet{}, false
}

// filterFieldKeys returns the fields the row's picker offers: those with
// suggestions, and the row's own field.
func (a *App) filterFieldKeys(current string) []string {
	fields := a.fields.Peek()
	keys := make([]string, 0, len(a.library.Peek().FieldFacets))
	found := false
	for _, facet := range a.library.Peek().FieldFacets {
		if facet.Key == current {
			found = true
		}
		if _, used := fields[facet.Key]; used && facet.Key != current {
			continue
		}
		if len(facet.Values) == 0 && facet.Key != current {
			continue
		}
		keys = append(keys, facet.Key)
	}
	if !found {
		keys = append(keys, current)
	}
	return keys
}

// filterFieldValues returns the values the library suggests for a field.
func (a *App) filterFieldValues(key string) []string {
	facet, ok := a.filterFacet(key)
	if !ok {
		return nil
	}
	values := make([]string, 0, len(facet.Values))
	for _, value := range facet.Values {
		values = append(values, value.Value)
	}
	return values
}

// --- date range filters ---------------------------------------------------

// filterDateToggle opens and closes the date range panel.
func (a *App) filterDateToggle() {
	ui.Button("").Label("Filter by date").Tooltip("Filter by date").Style(styleFilterButton).
		OnClick(func() { a.dateOpen.Set(!a.dateOpen.Peek()) }).
		Children(func() {
			sizedIcon(filterIconCalendar, 15).Style(s.Dynamic(func() s.Attr {
				if a.after.Get() != "" || a.before.Get() != "" {
					return s.TextColor(s.Palette.Accent)
				}
				return s.TextColor(s.Palette.TextMuted)
			}))
		})
}

// filterDatePanel is the date range editor under the toolbar. The fields take
// a date a keystroke at a time; only a whole YYYY-MM-DD date, or an empty
// field, is applied as the filter.
func (a *App) filterDatePanel() {
	after := ui.NewSignal(a.after.Peek())
	before := ui.NewSignal(a.before.Peek())
	apply := func(value *ui.Signal[string], target *ui.Signal[string]) {
		ui.Watch(value.Get, func(next, _ string) {
			if next != "" && len(next) != filterDateLength {
				return
			}
			if target.Peek() == next {
				return
			}
			target.Set(next)
			a.offset.Set(0)
			a.chosen.Clear()
		})
	}
	apply(after, a.after)
	apply(before, a.before)
	// A date cleared elsewhere, as by "Clear filters", clears its field too.
	follow := func(target *ui.Signal[string], value *ui.Signal[string]) {
		ui.Watch(target.Get, func(next, _ string) {
			if value.Peek() != next {
				value.Set(next)
			}
		})
	}
	follow(a.after, after)
	follow(a.before, before)
	ui.Row().Style(s.Of(styleFilterPanel, s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10))).Children(func() {
		sizedIcon(filterIconCalendar, 15).Style(s.TextColor(s.Palette.TextMuted))
		ui.Text("From").Style(styleSmallMuted)
		ui.TextInput(after).Placeholder("YYYY-MM-DD").MaxLength(filterDateLength).
			Label("Imported from").Style(s.Width(120))
		ui.Text("To").Style(styleSmallMuted)
		ui.TextInput(before).Placeholder("YYYY-MM-DD").MaxLength(filterDateLength).
			Label("Imported to").Style(s.Width(120))
		ui.Button("Reset").Style(styleFilterButton).OnClick(func() {
			after.Set("")
			before.Set("")
			a.after.Set("")
			a.before.Set("")
		})
		ui.Show(func() bool {
			incomplete := func(value string) bool { return value != "" && len(value) != filterDateLength }
			return incomplete(after.Get()) || incomplete(before.Get())
		}, func() {
			ui.Text("Dates apply as YYYY-MM-DD").Style(styleSmallMuted)
		})
	})
}
