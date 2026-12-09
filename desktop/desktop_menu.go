package main

import (
	"github.com/egoist/mygo"

	"github.com/axiomdam/axiomdam/desktop/nativeui"
)

// desktopMenu is the application menu of the native window: the file and edit
// commands, and the view commands that switch the workbench.
func desktopMenu(app *nativeui.App) *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{Role: mygo.RoleAppMenu},
		{Label: "File", Submenu: []*mygo.MenuItem{
			{Label: "Import Files…", Accelerator: "CmdOrCtrl+O", Click: func(*mygo.MenuItem, *mygo.Window) {
				app.Import()
			}},
			{Label: "Add Workspace…", Accelerator: "CmdOrCtrl+Shift+O", Click: func(*mygo.MenuItem, *mygo.Window) {
				app.AddWorkspace()
			}},
			{Label: "Settings…", Accelerator: "CmdOrCtrl+,", Click: func(*mygo.MenuItem, *mygo.Window) {
				app.Settings()
			}},
			mygo.Separator(),
			{Role: mygo.RoleClose},
		}},
		{Role: mygo.RoleEditMenu},
		{Label: "View", Submenu: []*mygo.MenuItem{
			{Label: "Grid View", Accelerator: "CmdOrCtrl+1", Click: func(*mygo.MenuItem, *mygo.Window) {
				app.ShowGrid()
			}},
			{Label: "List View", Accelerator: "CmdOrCtrl+2", Click: func(*mygo.MenuItem, *mygo.Window) {
				app.ShowList()
			}},
			mygo.Separator(),
			{Label: "Toggle Inspector", Accelerator: "CmdOrCtrl+I", Click: func(*mygo.MenuItem, *mygo.Window) {
				app.ToggleInspector()
			}},
			{Label: "Refresh Library", Accelerator: "CmdOrCtrl+R", Click: func(*mygo.MenuItem, *mygo.Window) {
				app.RefreshLibrary()
			}},
			mygo.Separator(),
			{Role: mygo.RoleToggleFullScreen},
			{Role: mygo.RoleToggleDevTools},
		}},
		{Label: "Asset", Submenu: []*mygo.MenuItem{
			{Label: "Select All on Page", Accelerator: "CmdOrCtrl+Shift+A", Click: func(*mygo.MenuItem, *mygo.Window) {
				app.SelectAllOnPage()
			}},
			{Label: "Move Selected to Trash", Accelerator: "CmdOrCtrl+Backspace", Click: func(*mygo.MenuItem, *mygo.Window) {
				app.TrashSelected()
			}},
		}},
		{Role: mygo.RoleWindowMenu},
	})
}
