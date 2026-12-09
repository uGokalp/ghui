package markdown

import (
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// tableState keeps a table's column widths, which only grow while the
// table is being written, so that its columns do not jump as its cells
// fill, and the widths of its cells' text, by the cells' rows.
type tableState struct {
	widths *ui.Signal[[]float32]
	aligns []parser.Align
	cells  map[*blockRow]cellWidth
	// buf is where a sync measures the widths.
	buf []float32
}

// cellWidth is the width of a cell's text as it was at a revision.
type cellWidth struct {
	rev   uint32
	end   int
	width float32
}

// syncTable makes a table's rows and cells follow it, and its columns'
// widths their cells': as wide as their widest, up to
// Theme.TableMaxColumn, beyond which they wrap.
func (st *viewState) syncTable(r *blockRow, j int, base spanStyle) {
	d := st.doc
	th := &st.th
	b := d.Block(j)
	ts := r.tab
	if ts == nil {
		ts = &tableState{widths: ui.NewSignalFunc[[]float32](nil, slices.Equal), cells: map[*blockRow]cellWidth{}}
		r.tab = ts
	}
	ts.aligns = b.Align
	cols := len(b.Align)
	padX := th.em(th.TableCellPadding[0])
	maxW := th.em(th.TableMaxColumn)
	// The widths are measured in the table's buffer, and become the
	// columns' only as they change.
	widths := slices.Grow(ts.buf[:0], cols)[:cols]
	clear(widths)
	if b.Open {
		copy(widths, ts.widths.Peek())
	}
	ts.buf = widths
	rows := st.kidsOf(r)
	for k := j + 1; k < b.Next; k = d.Block(k).Next {
		row := st.rowOf(r, k)
		if row.number == nil {
			row.number = ui.NewSignal(0)
		}
		row.number.Set(rows.n)
		rb := d.Block(k)
		s := base
		if rb.Header {
			s.weight = th.StrongWeight
		}
		cells := st.kidsOf(row)
		for cell := k + 1; cell < rb.Next && cells.n < cols; cell = d.Block(cell).Next {
			cr := st.rowOf(row, cell)
			if cr.number == nil {
				cr.number, cr.plain = ui.NewSignal(0), ui.NewSignal("")
			}
			cr.number.Set(cells.n)
			built := st.syncPara(cr, cell, s)
			cb := d.Block(cell)
			cw, ok := ts.cells[cr]
			if !ok || built && (cw.rev != cb.Revision() || cw.end != cb.End || cb.Healed() || !cr.para.fading) {
				// As wide as what the cell shows: its spans, code in its
				// own font, and its objects.
				cw = cellWidth{cb.Revision(), cb.End, st.measure(&cr.para, s)}
				ts.cells[cr] = cw
			}
			k := cells.n
			w := cw.width
			if cr.cellImages = imagesOnly(d.Inlines(cell)); cr.cellImages {
				st.syncImages(cr, cell)
				w = st.imagesWidth(cr.imgs.Peek(), nil)
				// Its images are named, each.
				cr.plain.Set("")
			}
			widths[k] = max(widths[k], min(w, maxW)+2*padX+1)
			cells.add(cr)
		}
		st.setKids(row, &cells)
		rows.add(row)
	}
	st.setKids(r, &rows)
	for cr := range ts.cells {
		if cr.pass != st.pass {
			delete(ts.cells, cr)
		}
	}
	if !slices.Equal(widths, ts.widths.Peek()) {
		ts.widths.Set(slices.Clone(widths))
	}
}

// measure returns the width of paragraph p in base style s, on one line.
func (st *viewState) measure(p *para, s spanStyle) float32 {
	th := &st.th
	spans := p.spans
	if len(p.objects) > 0 {
		// An object is as wide as it draws.
		spans = slices.Clone(spans)
		for _, pc := range p.pieces {
			if pc.obj > 0 {
				spans[pc.end-1].ObjectWidth = p.objects[pc.obj-1].w
			}
		}
	}
	l := st.c.ShapeRichText(spans, style.Of(style.Font(th.Font), style.FontSize(th.FontSize), style.FontWeight(s.weight)), 0)
	return l.Width
}

// imagesWidth is how wide a cell of images wants to be: the images
// loaded as large as they are, side by side, and room for the
// description of each still loading. srcs, when given, are the images'
// readers, followed.
func (st *viewState) imagesWidth(refs []imageRef, srcs []ui.Reader[ui.ImageSource]) float32 {
	th := &st.th
	var w float32
	for i, ref := range refs {
		var src ui.ImageSource
		if srcs != nil && srcs[i] != nil {
			src = srcs[i].Get()
		} else if v, ok := st.o.images.Load(ref.dest); ok {
			e := v.(*imageEntry)
			e.mu.Lock()
			src = e.src
			e.mu.Unlock()
		}
		if iw, _ := imageSize(src); iw > 0 {
			w += iw
		} else {
			w += th.em(6)
		}
	}
	return w + float32(max(len(refs)-1, 0))*th.em(0.5)
}

// table makes a table: rows of cells as wide as their columns, scrolling
// sideways when wider than the view.
func (st *viewState) table(r *blockRow) {
	th := &st.th
	ts := r.tab
	padX, padY := th.em(th.TableCellPadding[0]), th.em(th.TableCellPadding[1])
	maxW := th.em(th.TableMaxColumn)
	border := th.TableBorder
	ui.Column().Style(style.Overflow(style.ScrollX), style.Align(style.Start)).Children(func() {
		grid := ui.Column().Style(style.BorderWidth(1), style.BorderColor(border), style.Radius(th.em(0.3)), style.Overflow(style.Clip), style.NoShrink(true)).Role(ui.RoleTable)
		grid.Children(func() {
			ui.For(r.kids, rowKey, func(row *blockRow) {
				header := row.key.header
				el := ui.Row().Role(ui.RoleRow).Style(style.Dynamic(func() style.Attr {
					s := style.Align(style.Stretch)
					if header {
						s = style.Of(s, style.Background(th.TableHeader))
					} else if row.number.Get()%2 == 1 && th.TableStripe.IsSet() {
						// Every other row after the header.
						s = style.Of(s, style.Background(th.TableStripe))
					}
					return s
				}))
				el.Draw(func(p *ui.Painter, b ui.Rect) {
					if row.number.Peek() > 0 {
						p.Fill(ui.Rect{X: b.X, Y: b.Y, W: b.W, H: 1}, border, 0)
					}
				})
				el.Children(func() {
					ui.For(row.kids, rowKey, func(cell *blockRow) {
						role := ui.RoleCell
						if header {
							role = ui.RoleColumnHeader
						}
						box := ui.Column().Role(role).Style(style.Dynamic(func() style.Attr {
							k := cell.number.Get()
							s := style.Of(style.Padding(padY, padX), style.NoShrink(true))
							if w := ts.widths.Get(); k < len(w) {
								s = style.Of(s, style.Width(w[k]))
							}
							return s
						}))
						box.Label(cell.plain)
						box.Draw(func(p *ui.Painter, b ui.Rect) {
							if cell.number.Peek() > 0 {
								p.Fill(ui.Rect{X: b.X, Y: b.Y, W: 1, H: b.H}, border, 0)
							}
						})
						box.Children(func() {
							align := style.Start
							if k := cell.number.Peek(); k < len(ts.aligns) {
								switch ts.aligns[k] {
								case parser.AlignCenter:
									align = style.Center
								case parser.AlignRight:
									align = style.End
								}
							}
							s := style.TextAlign(align)
							if header {
								s = style.Of(s, style.FontWeight(th.StrongWeight))
							}
							if !cell.cellImages {
								st.text(cell, s)
								return
							}
							st.images(st.c, cell)
							// The column widens to the images as they load.
							refs := cell.imgs.Peek()
							srcs := make([]ui.Reader[ui.ImageSource], len(refs))
							for i, ref := range refs {
								if !ref.pending {
									srcs[i] = st.image(st.c, ref.dest)
								}
							}
							ui.Watch(func() float32 { return st.imagesWidth(refs, srcs) }, func(w, _ float32) {
								k := cell.number.Peek()
								widths := ts.widths.Peek()
								if want := min(w, maxW) + 2*padX + 1; k < len(widths) && want > widths[k] {
									widths = slices.Clone(widths)
									widths[k] = want
									ts.widths.Set(widths)
								}
							})
						})
					})
				})
			})
		})
	})
}

// spansText returns the text of spans.
func spansText(spans []ui.Span) string {
	n := 0
	for _, s := range spans {
		n += len(s.Text)
	}
	b := make([]byte, 0, n)
	for _, s := range spans {
		b = append(b, s.Text...)
	}
	return string(b)
}
