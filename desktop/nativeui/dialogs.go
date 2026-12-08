package nativeui

import (
	"context"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// confirmDialog is the app's confirmation sheet: a destructive or plain
// action the user must approve, with its error shown in place.
func (a *App) confirmDialog() {
	ui.Dialog(a.confirmOpen, func(panel ui.Element) {
		panel.Style(s.Of(s.Width(460), s.Padding(24), s.Gap(12)))
		ui.Text(a.confirmTitle.Peek()).Style(s.Of(s.FontSize(18), s.FontWeight(s.Bold)))
		ui.Text(a.confirmMessage.Peek()).Style(styleMuted)
		ui.Show(func() bool { return a.confirmErr.Get() != "" }, func() {
			ui.Text(func() string { return a.confirmErr.Get() }).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.Danger)))
		})
		ui.Row().Style(styleDialogFooter).Children(func() {
			ui.Button("Cancel").Disabled(func() bool { return a.confirmBusy.Get() }).OnClick(func() {
				a.confirmDone()
			})
			run := ui.Button(func() string {
				if a.confirmBusy.Get() {
					return "Working…"
				}
				return a.confirmAction.Peek()
			})
			if a.confirmDestructive.Peek() {
				run.Style(s.Of(s.Background(s.Palette.Danger), s.TextColor(s.Palette.InverseText)))
			} else {
				run.Style(s.Of(s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText)))
			}
			run.Disabled(func() bool { return a.confirmBusy.Get() }).OnClick(func() { a.runConfirm() })
		})
	})
}

// runConfirm runs the action the confirmation dialog holds.
func (a *App) runConfirm() {
	work := a.confirmRun
	if work == nil {
		return
	}
	a.confirmBusy.Set(true)
	a.confirmErr.Set("")
	runAsync(a,
		func() (struct{}, error) {
			ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
			defer cancel()
			return struct{}{}, work(ctx)
		},
		func(_ struct{}, err error) {
			if err != nil {
				a.confirmBusy.Set(false)
				a.confirmErr.Set(err.Error())
				return
			}
			success := a.confirmSuccess.Peek()
			a.confirmDone()
			if success != "" {
				a.notify(success)
			}
			a.refresh()
		})
}

// dialogTitle makes the heading of a dialog.
func dialogTitle(text string) ui.Element {
	return ui.Text(text).Style(s.Of(s.FontSize(18), s.FontWeight(s.Bold)))
}

// dialogButtons lays out a dialog's footer buttons.
func dialogButtons(children func()) ui.Element {
	return ui.Row().Style(styleDialogFooter).Children(children)
}

// fieldColumn stacks a label over its control.
func fieldColumn(label string, control func()) ui.Element {
	return ui.Column().Style(styleFormField).Children(func() {
		ui.Text(label).Style(styleFieldLabel)
		control()
	})
}

// errorLine shows an error under a form, when it is set.
func errorLine(message *ui.Signal[string]) {
	ui.Show(func() bool { return message.Get() != "" }, func() {
		ui.Text(func() string { return message.Get() }).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.Danger)))
	})
}

// noticeLine shows a confirmation under a form, when it is set.
func noticeLine(message *ui.Signal[string]) {
	ui.Show(func() bool { return message.Get() != "" }, func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
			sizedIcon(iconCheck, 13).Style(s.TextColor(s.Palette.Success))
			ui.Text(func() string { return message.Get() }).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.Success)))
		})
	})
}
