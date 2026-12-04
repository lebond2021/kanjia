package face

// Tiling exists because the detector always resizes its input to Size (640).
// Feed it a 2560 px frame and a person 157 px tall becomes 39 px, with the face
// around 12 px — below MinFacePx, so the face is dropped before it is ever
// looked at. Scanning the same frame in 960 px tiles keeps that face at 26 px
// in model space, which is inside the range YuNet was trained on.
//
// Overlap matters: a face sitting exactly on a seam is cut in half in both
// tiles. With a 12.5% overlap every face that is not clipped by the frame edge
// appears whole in at least one tile, and the duplicates are removed by NMS.

// tileBoxes returns the scan rectangles covering w×h. Tiles are anchored to the
// far edge instead of running past it, so the last column/row is not padded.
func tileBoxes(w, h, tile int) []Box {
	if tile <= 0 || w <= 0 || h <= 0 {
		return nil
	}
	if w <= tile && h <= tile {
		return []Box{{X: 0, Y: 0, W: float64(w), H: float64(h)}}
	}
	step := tile - tile/8
	if step < 1 {
		step = 1
	}
	var xs []int
	for x := 0; ; x += step {
		if x+tile >= w {
			xs = append(xs, max(0, w-tile))
			break
		}
		xs = append(xs, x)
	}
	var ys []int
	for y := 0; ; y += step {
		if y+tile >= h {
			ys = append(ys, max(0, h-tile))
			break
		}
		ys = append(ys, y)
	}
	out := make([]Box, 0, len(xs)*len(ys))
	for _, y := range ys {
		for _, x := range xs {
			out = append(out, Box{X: float64(x), Y: float64(y), W: float64(tile), H: float64(tile)})
		}
	}
	return out
}

// clippedByTile reports whether a face touches a tile border that is not also a
// frame border, meaning another tile saw more of it.
func clippedByTile(b Box, tx, ty, tw, th, w, h int) bool {
	const slack = 1.5
	if tx > 0 && b.X <= float64(tx)+slack {
		return true
	}
	if tx+tw < w && b.X+b.W >= float64(tx+tw)-slack {
		return true
	}
	if ty > 0 && b.Y <= float64(ty)+slack {
		return true
	}
	if ty+th < h && b.Y+b.H >= float64(ty+th)-slack {
		return true
	}
	return false
}

// DetectTiledAndEmbed scans the frame in tiles and embeds what it finds. The
// embeddings are computed on the full frame so the alignment sees the whole
// face, not the tile it was found in.
func (e *Engine) DetectTiledAndEmbed(rgb []byte, w, h, tile int) ([]Candidate, error) {
	boxes := tileBoxes(w, h, tile)
	if len(boxes) <= 1 {
		return e.DetectAndEmbed(rgb, w, h)
	}
	limit := e.opt.MaxFaces * 2
	faces := make([]Face, 0, 8)
	for _, t := range boxes {
		tx, ty, tw, th := int(t.X), int(t.Y), int(t.W), int(t.H)
		crop, cw, ch := CropRGB(rgb, w, h, t)
		if cw < 32 || ch < 32 {
			continue
		}
		got, err := e.det.Detect(crop, cw, ch)
		if err != nil {
			return nil, err
		}
		for _, f := range got {
			f.Box.X += float64(tx)
			f.Box.Y += float64(ty)
			for k := range f.Landmarks {
				f.Landmarks[k][0] += float64(tx)
				f.Landmarks[k][1] += float64(ty)
			}
			if clippedByTile(f.Box, tx, ty, tw, th, w, h) {
				continue
			}
			if f.Box.X < 0 || f.Box.Y < 0 || f.Box.X+f.Box.W > float64(w) || f.Box.Y+f.Box.H > float64(h) {
				continue
			}
			faces = append(faces, f)
		}
	}
	faces = nmsFaces(faces, 0.4)
	if len(faces) > limit {
		faces = faces[:limit]
	}
	out := make([]Candidate, 0, len(faces))
	for _, f := range faces {
		if e.opt.MinFacePx > 0 && (f.Box.W < e.opt.MinFacePx || f.Box.H < e.opt.MinFacePx) {
			continue
		}
		vec, err := e.rec.EmbedFace(rgb, w, h, f)
		if err != nil {
			continue
		}
		out = append(out, Candidate{Face: f, Vec: vec})
	}
	return out, nil
}
