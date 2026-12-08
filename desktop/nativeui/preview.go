package nativeui

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"

	"github.com/axiomdam/axiomdam/desktop/localstore"
)

// inspectorPreviewHeight is how tall the preview picture is at the top of the
// inspector.
const inspectorPreviewHeight = 190

var (
	// inspectorPreviewFrame is the rounded box the picture sits in, sized so
	// the panel does not jump as pictures of different shapes load.
	inspectorPreviewFrame = s.Of(s.Width(s.Fill), s.Height(inspectorPreviewHeight), s.Radius(8),
		s.Overflow(s.Clip), s.Background(s.Palette.SurfaceHover), s.Position(s.Relative),
		s.Align(s.Center), s.Justify(s.Center))

	// inspectorPreviewFill covers a box, for pictures and the layers over them.
	inspectorPreviewFill = s.Of(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0))

	// inspectorPreviewOverlay centers a spinner over the picture.
	inspectorPreviewOverlay = s.Of(inspectorPreviewFill, s.Align(s.Center), s.Justify(s.Center),
		s.Gap(8), s.Background(s.RGBA(0, 0, 0, 0.18)))
)

// inspectorVideo is the state of a video preview: the player, once the
// original is copied to a temporary file and the system's media framework has
// opened it, and the directory that file lives in.
type inspectorVideo struct {
	player  *ui.Signal[*ui.VideoPlayer]
	loading *ui.Signal[bool]
	failure *ui.Signal[string]

	mu     sync.Mutex
	dir    string
	closed bool
}

// newInspectorVideo makes the state of a video preview. loading starts true
// when the preview will actually open a player, so the frame that first shows
// it waits rather than flashing the fallback picture.
func newInspectorVideo(active bool) *inspectorVideo {
	return &inspectorVideo{
		player:  ui.NewSignal[*ui.VideoPlayer](nil),
		loading: ui.NewSignal(active),
		failure: ui.NewSignal(""),
	}
}

// publish puts the open player in the view and records the directory its file
// lives in, or closes and removes both when the panel went meanwhile.
func (v *inspectorVideo) publish(player *ui.VideoPlayer, directory string) {
	v.mu.Lock()
	if v.closed {
		v.mu.Unlock()
		player.Close()
		os.RemoveAll(directory)
		return
	}
	v.dir = directory
	v.mu.Unlock()
	v.loading.Set(false)
	v.player.Set(player)
}

// fail ends the preview with a message, which the panel shows under the
// picture.
func (v *inspectorVideo) fail(message string) {
	v.loading.Set(false)
	v.failure.Set(message)
}

// close stops the player and removes the temporary file: the inspector's
// cleanup when the body is made for another asset, or the window closes.
func (v *inspectorVideo) close() {
	v.mu.Lock()
	v.closed = true
	directory := v.dir
	v.dir = ""
	v.mu.Unlock()
	if player := v.player.Peek(); player != nil {
		player.Close()
	}
	if directory != "" {
		os.RemoveAll(directory)
	}
}

// inspectorPreview shows the selected asset at the top of the inspector: the
// thumbnail of an image, a video playing from a temporary file with a small
// transport, or the kind's icon and a note for the kinds the native UI cannot
// preview yet.
func (a *App) inspectorPreview(asset localstore.Asset) {
	version := asset.CurrentVersion
	picture := ui.NewSignalFunc[ui.ImageSource](nil, nil)
	thumbLoading := ui.NewSignal(false)
	thumbErr := ui.NewSignal("")

	// The thumbnail of the current version, decoded off the main thread. The
	// version can change under the panel, as a version is made current.
	previewedRef := ""
	ui.Watch(a.detail.Get, func(current *localstore.Asset, _ *localstore.Asset) {
		if current == nil || current.ID != asset.ID {
			return
		}
		if ref := current.CurrentVersion.ThumbnailRef; ref == "" || ref == previewedRef {
			return
		}
		previewedRef = current.CurrentVersion.ThumbnailRef
		thumbnailVersion := current.CurrentVersion
		thumbLoading.Set(true)
		runAsync(a,
			func() (ui.ImageSource, error) {
				ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
				defer cancel()
				data, err := a.api.Thumbnail(ctx, thumbnailVersion)
				if err != nil {
					return nil, err
				}
				if len(data) == 0 {
					return nil, nil
				}
				bitmap, err := ui.DecodeBitmapScaled(data, 960)
				if err != nil {
					return nil, err
				}
				return bitmap, nil
			},
			func(source ui.ImageSource, err error) {
				thumbLoading.Set(false)
				if err != nil {
					thumbErr.Set(err.Error())
					return
				}
				thumbErr.Set("")
				picture.Set(source)
			})
	})

	media := newInspectorVideo(version.Kind == "video" && !a.syncLoads)
	if version.Kind == "video" && !a.syncLoads {
		a.startVideoPreview(version, media)
		// Cmd+I hides the panel without closing it: the sound of a video
		// plays on unseen, so pause it while the inspector is away.
		ui.Watch(func() bool {
			return media.player.Get() != nil && a.inspectorOpen.Get()
		}, func(active, _ bool) {
			if active {
				return
			}
			if player := media.player.Peek(); player != nil {
				player.Pause()
			}
		})
	}

	ui.Column().Style(s.Gap(6)).Children(func() {
		ui.Box().Style(inspectorPreviewFrame).Children(func() {
			sizedIcon(kindIcon(version.Kind), 40).Style(s.TextColor(s.Palette.TextMuted))
			ui.Image(func() ui.ImageSource { return picture.Get() }).Fit(ui.Contain).
				Label("Asset preview").Style(inspectorPreviewFill)
			ui.Show(func() bool { return media.player.Get() != nil }, func() {
				ui.Video(media.player.Peek()).Fit(ui.Contain).
					Label("Video preview").Style(inspectorPreviewFill)
			})
			ui.Show(func() bool { return thumbLoading.Get() || media.loading.Get() }, func() {
				ui.Row().Style(inspectorPreviewOverlay).Children(func() {
					ui.Spinner()
					ui.Text("Loading preview…").Style(styleSmallMuted)
				})
			})
		})
		ui.Show(func() bool { return media.player.Get() != nil }, func() {
			inspectorVideoTransport(media.player.Peek())
		})
		ui.Show(func() bool { return media.failure.Get() != "" }, func() {
			ui.Text(func() string { return media.failure.Get() }).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.Danger)))
		})
		ui.Show(func() bool { return thumbErr.Get() != "" && version.Kind != "video" }, func() {
			ui.Text(func() string { return "The preview could not be loaded: " + thumbErr.Get() }).Style(styleSmallMuted)
		})
		if note := inspectorPreviewNote(version.Kind); note != "" {
			ui.Text(note).Style(styleSmallMuted)
		}
	})
}

// inspectorPreviewNote says why a kind has no in-app preview, or "" when it
// has one.
func inspectorPreviewNote(kind string) string {
	switch kind {
	case "audio":
		return "Audio playback is not available in the native UI yet."
	case "image", "video":
		return ""
	default:
		return "In-app preview is not available for this file kind yet."
	}
}

// startVideoPreview copies the current version's original to a temporary file
// off the main thread, then opens it with the system's media framework on the
// main thread: players are made there, and one the panel went before is closed
// at once. The cleanup it registers removes the file.
func (a *App) startVideoPreview(version localstore.Version, media *inspectorVideo) {
	ui.OnCleanup(media.close)
	a.dispatch(func() {
		ctx, cancel := context.WithTimeout(context.Background(), dataTimeout)
		defer cancel()
		reader, err := a.api.OpenOriginal(ctx, version)
		if err != nil {
			a.post(func() { media.fail("The video preview could not be opened: " + err.Error()) })
			return
		}
		defer reader.Close()
		directory, err := os.MkdirTemp("", "axiomdam-preview-*")
		if err != nil {
			a.post(func() { media.fail("The video preview could not be prepared: " + err.Error()) })
			return
		}
		path := filepath.Join(directory, "preview"+filepath.Ext(version.Filename))
		file, err := os.Create(path)
		if err != nil {
			os.RemoveAll(directory)
			a.post(func() { media.fail("The video preview could not be prepared: " + err.Error()) })
			return
		}
		_, copyErr := io.Copy(file, reader)
		closeErr := file.Close()
		if copyErr != nil || closeErr != nil {
			os.RemoveAll(directory)
			a.post(func() { media.fail("The video preview could not be copied: " + errText(copyErr)) })
			return
		}
		a.post(func() {
			player, err := video.Open(path)
			if err != nil {
				os.RemoveAll(directory)
				media.fail("The video could not be played: " + err.Error())
				return
			}
			media.publish(player, directory)
		})
	})
}

// inspectorVideoTransport is the small transport under a video preview: play
// or pause, a position slider that follows the playback and seeks it when
// dragged, and the clock.
func inspectorVideoTransport(player *ui.VideoPlayer) {
	seek := ui.NewSignal(0.0)
	ui.Watch(func() float64 { return player.Position().Seconds() },
		func(position, _ float64) { seek.Set(position) })
	ui.Watch(seek.Get, func(position, _ float64) {
		if math.Abs(position-player.Position().Seconds()) > 0.3 {
			player.Seek(time.Duration(position * float64(time.Second)))
		}
	})
	ui.Column().Style(s.Gap(4)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Button(func() string {
				if player.IsPlaying() {
					return "Pause"
				}
				return "Play"
			}).OnClick(func() {
				if player.Playing() {
					player.Pause()
				} else {
					player.Play()
				}
			})
			ui.Dynamic(func() {
				// Made again once the length of the video is known.
				ui.Slider(seek, 0, max(player.Duration().Seconds(), 0.001)).
					Label("Video position").Style(s.Grow(1))
			})
			ui.Text(func() string {
				return inspectorClock(player.Position()) + " / " + inspectorClock(player.Duration())
			}).Style(styleSmallMuted)
		})
		// A player that could not play the file says so once its decoder
		// reports it; the thumbnail behind the picture stays as the fallback.
		ui.Text(func() string {
			if err := player.Err(); err != nil {
				return "This video could not be played: " + err.Error()
			}
			return ""
		}).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.Danger)))
	})
}

// inspectorClock formats a playback time as minutes and seconds.
func inspectorClock(duration time.Duration) string {
	seconds := int(duration.Round(time.Second) / time.Second)
	if seconds < 0 {
		seconds = 0
	}
	return fmt.Sprintf("%d:%02d", seconds/60, seconds%60)
}
