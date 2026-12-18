//go:build gui

package appui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
)

// cardBox wraps content in a white rounded card (Apple grouped style).
func cardBox(objs ...fyne.CanvasObject) fyne.CanvasObject {
	bg := canvas.NewRectangle(colWhite)
	bg.CornerRadius = 12
	bg.StrokeColor = colHairline
	bg.StrokeWidth = 1
	inner := container.NewPadded(container.NewVBox(objs...))
	return container.NewStack(bg, inner)
}

// sectionTitle is a small gray group header.
func sectionTitle(text string) *widget.Label {
	l := widget.NewLabelWithStyle(text, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	l.TextStyle = fyne.TextStyle{Bold: true}
	return l
}

func mutedLabel(text string) *widget.Label {
	l := widget.NewLabel(text)
	return l
}

// tappable is a minimal click target wrapping one object.
type tappable struct {
	widget.BaseWidget
	bg      *canvas.Rectangle
	content fyne.CanvasObject
	onTap   func()
}

func newTappable(bgColor color.Color, radius float32, content fyne.CanvasObject, onTap func()) *tappable {
	t := &tappable{bg: canvas.NewRectangle(bgColor), content: content, onTap: onTap}
	t.bg.CornerRadius = radius
	t.ExtendBaseWidget(t)
	return t
}

func (t *tappable) SetBG(c color.Color) {
	t.bg.FillColor = c
	t.bg.Refresh()
}

func (t *tappable) Tapped(_ *fyne.PointEvent) {
	if t.onTap != nil {
		t.onTap()
	}
}

func (t *tappable) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(container.NewStack(t.bg, t.content))
}

// switchWidget is an iOS-style green switch.
type switchWidget struct {
	widget.BaseWidget
	pill    *canvas.Rectangle
	knob    *canvas.Circle
	checked bool
	onChg   func(bool)
}

func newSwitch(checked bool, onChg func(bool)) *switchWidget {
	s := &switchWidget{pill: canvas.NewRectangle(colSegTrack), knob: canvas.NewCircle(colWhite), checked: checked, onChg: onChg}
	s.pill.CornerRadius = 12.5
	s.ExtendBaseWidget(s)
	s.apply()
	return s
}

func (s *switchWidget) MinSize() fyne.Size { return fyne.NewSize(42, 25) }

func (s *switchWidget) SetChecked(v bool) {
	s.checked = v
	s.apply()
	s.Refresh()
}

func (s *switchWidget) apply() {
	if s.checked {
		s.pill.FillColor = colGreen
	} else {
		s.pill.FillColor = colSegTrack
	}
}

func (s *switchWidget) Tapped(_ *fyne.PointEvent) {
	s.checked = !s.checked
	s.apply()
	s.Refresh()
	if s.onChg != nil {
		s.onChg(s.checked)
	}
}

func (s *switchWidget) CreateRenderer() fyne.WidgetRenderer {
	return &switchRenderer{s: s}
}

type switchRenderer struct{ s *switchWidget }

func (r *switchRenderer) Layout(size fyne.Size) {
	r.s.pill.Resize(size)
	r.s.pill.Move(fyne.NewPos(0, 0))
	d := size.Height - 4
	r.s.knob.Resize(fyne.NewSize(d, d))
	x := float32(2)
	if r.s.checked {
		x = size.Width - d - 2
	}
	r.s.knob.Move(fyne.NewPos(x, 2))
}
func (r *switchRenderer) MinSize() fyne.Size { return r.s.MinSize() }
func (r *switchRenderer) Refresh() {
	r.Layout(r.s.Size())
	canvas.Refresh(r.s.pill)
	canvas.Refresh(r.s.knob)
}
func (r *switchRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.s.pill, r.s.knob}
}
func (r *switchRenderer) Destroy() {}

// segmented is an Apple segmented control.
type segmented struct {
	widget.BaseWidget
	items   []string
	sel     int
	onChg   func(int)
	segs    []*tappable
	labels  []*canvas.Text
	box     *fyne.Container
	trackBg *canvas.Rectangle
}

func newSegmented(items []string, sel int, onChg func(int)) *segmented {
	s := &segmented{items: items, sel: sel, onChg: onChg, trackBg: canvas.NewRectangle(colSegTrack)}
	s.trackBg.CornerRadius = 9
	s.ExtendBaseWidget(s)
	s.box = container.NewHBox()
	for i, it := range items {
		idx := i
		lbl := canvas.NewText(it, colMuted)
		lbl.TextSize = 12.5
		s.labels = append(s.labels, lbl)
		tap := newTappable(color.Transparent, 7, container.NewCenter(lbl), func() { s.Select(idx) })
		tap.Resize(fyne.NewSize(86, 26))
		s.segs = append(s.segs, tap)
		s.box.Add(tap)
	}
	s.paint()
	return s
}

func (s *segmented) Select(i int) {
	if i == s.sel {
		return
	}
	s.sel = i
	s.paint()
	s.Refresh()
	if s.onChg != nil {
		s.onChg(i)
	}
}

func (s *segmented) paint() {
	for i, tap := range s.segs {
		if i == s.sel {
			tap.SetBG(colWhite)
			s.labels[i].Color = colText
			s.labels[i].TextStyle = fyne.TextStyle{Bold: true}
		} else {
			tap.SetBG(color.Transparent)
			s.labels[i].Color = colMuted
			s.labels[i].TextStyle = fyne.TextStyle{}
		}
		s.labels[i].Refresh()
	}
}

func (s *segmented) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(container.NewStack(s.trackBg, container.NewPadded(s.box)))
}

// navItem is a sidebar row with a selection background.
type navItem struct {
	*tappable
	label *widget.Label
	badge *canvas.Text
	bgDot *canvas.Circle
}

func newNavItem(text string, onTap func()) *navItem {
	lbl := widget.NewLabelWithStyle(text, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	n := &navItem{label: lbl}
	inner := container.New(layoutPadded{8, 5}, lbl)
	n.tappable = newTappable(color.Transparent, 8, inner, onTap)
	return n
}

// layoutPadded insets its single child by fixed amounts.
type layoutPadded struct{ x, y float32 }

func (l layoutPadded) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	for _, o := range objs {
		o.Move(fyne.NewPos(l.x, l.y))
		o.Resize(fyne.NewSize(size.Width-2*l.x, size.Height-2*l.y))
	}
}
func (l layoutPadded) MinSize(objs []fyne.CanvasObject) fyne.Size {
	var w, h float32
	for _, o := range objs {
		m := o.MinSize()
		if m.Width > w {
			w = m.Width
		}
		if m.Height > h {
			h = m.Height
		}
	}
	return fyne.NewSize(w+2*l.x, h+2*l.y)
}

func (n *navItem) SetActive(on bool) {
	if on {
		n.tappable.SetBG(colHover)
	} else {
		n.tappable.SetBG(color.Transparent)
	}
}
