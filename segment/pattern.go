package segment

import (
	"math"
)

// patternFit segments the image into a brick (staggered rows) or a regular
// grid pattern. Row spacing and phase are found by matching horizontal
// edge evidence (mortar lines / tile joints); columns are then fitted either
// per row (brick) or globally (grid).
func patternFit(f *Field, p Params, brick bool) *Labels {
	w, h := f.W, f.H
	sm := f.blur(math.Max(p.Sigma, 1), p.Wrap)
	gx, gy := edgeMaps(sm, p.Wrap)

	// horizontal joints: mean vertical gradient per row
	profY := make([]float64, h)
	for y := 0; y < h; y++ {
		var s float64
		for x := 0; x < w; x++ {
			s += float64(gy[y*w+x])
		}
		profY[y] = s / float64(w)
	}
	py, phy := fit1D(profY, p.Rows, max(p.MinRows, 1), max(p.MaxRows, p.MinRows, 1), p.Wrap)
	nRows := 0
	if p.Wrap {
		nRows = int(math.Round(float64(h) / py))
	}
	rowOf := func(y int) int {
		r := int(math.Floor((float64(y) - phy) / py))
		if nRows > 0 {
			r = ((r % nRows) + nRows) % nRows
		}
		return r
	}
	tol := lineTolerance(py)

	// column profiles per row band (pixels close to the joints are skipped)
	bandProf := map[int][]float64{}
	bandCnt := map[int]int{}
	for y := 0; y < h; y++ {
		t := math.Mod(float64(y)-phy, py)
		if t < 0 {
			t += py
		}
		if t < float64(tol) || t > py-float64(tol) {
			continue
		}
		r := 0
		if brick {
			r = rowOf(y)
		}
		pr := bandProf[r]
		if pr == nil {
			pr = make([]float64, w)
			bandProf[r] = pr
		}
		for x := 0; x < w; x++ {
			pr[x] += float64(gx[y*w+x])
		}
		bandCnt[r]++
	}
	if len(bandProf) == 0 { // rows too thin: use everything
		pr := make([]float64, w)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				pr[x] += float64(gx[y*w+x])
			}
		}
		bandProf[0], bandCnt[0] = pr, h
	}
	profs := make([][]float64, 0, len(bandProf))
	keys := make([]int, 0, len(bandProf))
	for r, pr := range bandProf {
		for x := range pr {
			pr[x] /= float64(bandCnt[r])
		}
		profs = append(profs, pr)
		keys = append(keys, r)
	}
	px, phases := fitColumns(profs, p.Cols, max(p.MinCols, 1), max(p.MaxCols, p.MinCols, 1), p.Wrap)
	phaseOf := map[int]float64{}
	for i, r := range keys {
		phaseOf[r] = phases[i]
	}
	nCols := 0
	if p.Wrap {
		nCols = int(math.Round(float64(w) / px))
	}

	l := &Labels{W: w, H: h, L: make([]int32, w*h)}
	ids := map[[2]int]int32{}
	for y := 0; y < h; y++ {
		r := rowOf(y)
		ph := phaseOf[0]
		if brick {
			var ok bool
			if ph, ok = phaseOf[r]; !ok {
				ph = phaseOf[keys[0]]
			}
		}
		for x := 0; x < w; x++ {
			c := int(math.Floor((float64(x) - ph) / px))
			if nCols > 0 {
				c = ((c % nCols) + nCols) % nCols
			}
			key := [2]int{r, c}
			id, ok := ids[key]
			if !ok {
				id = int32(len(ids))
				ids[key] = id
			}
			l.L[y*w+x] = id
		}
	}
	l.N = len(ids)
	return l
}

func edgeMaps(f *Field, wrap bool) (gx, gy []float32) {
	w, h := f.W, f.H
	gx = make([]float32, w*h)
	gy = make([]float32, w*h)
	at := func(x, y int) int {
		if !wrap {
			x = min(max(x, 0), w-1)
			y = min(max(y, 0), h-1)
		}
		i, _ := idx(x, y, w, h, true)
		return i
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*w + x
			l, r, u, d := at(x-1, y), at(x+1, y), at(x, y-1), at(x, y+1)
			var sx, sy float32
			for k := 0; k < f.Dims; k++ {
				sx += abs32(f.F[r*f.Dims+k] - f.F[l*f.Dims+k])
				sy += abs32(f.F[d*f.Dims+k] - f.F[u*f.Dims+k])
			}
			gx[i], gy[i] = sx, sy
		}
	}
	return
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func lineTolerance(period float64) int {
	return max(1, int(math.Round(period*0.06)))
}

// candidatePeriods returns the periods to test for a signal of length n.
// Tileable images only allow whole counts; others allow any spacing.
func candidatePeriods(n, fixed, cmin, cmax int, wrap bool) []float64 {
	if fixed > 0 {
		return []float64{float64(n) / float64(fixed)}
	}
	cmax = min(cmax, n/3)
	cmin = min(cmin, cmax)
	var out []float64
	if wrap {
		for c := cmin; c <= cmax; c++ {
			out = append(out, float64(n)/float64(c))
		}
		return out
	}
	lo, hi := float64(n)/float64(max(cmax, 1)), float64(n)/float64(max(cmin, 1))
	for pd := lo; pd <= hi+1e-9; pd += 0.25 {
		out = append(out, pd)
	}
	return out
}

// lineScore is the mean evidence on the lines phase + k*period.
func lineScore(prof []float64, period, phase float64, wrap bool) float64 {
	n := len(prof)
	tol := lineTolerance(period)
	var s float64
	var cnt int
	for t := phase; t < float64(n); t += period {
		c := int(math.Round(t))
		best := 0.0
		for j := -tol; j <= tol; j++ {
			k := c + j
			if wrap {
				k = ((k % n) + n) % n
			} else if k < 0 || k >= n {
				continue
			}
			best = math.Max(best, prof[k])
		}
		s += best
		cnt++
	}
	if cnt == 0 {
		return 0
	}
	return s / float64(cnt)
}

func bestPhase(prof []float64, period float64, wrap bool) (phase, score float64) {
	step := 1.0
	for ph := 0.0; ph < period; ph += step {
		if s := lineScore(prof, period, ph, wrap); s > score {
			score, phase = s, ph
		}
	}
	return
}

// pickPeriod chooses the best period, preferring the finest period whose
// score is close to the best and that subdivides it evenly. Coarser
// sub-patterns (every 2nd joint) otherwise score the same as the real one.
func pickPeriod(periods, scores []float64) int {
	bi := 0
	for i, s := range scores {
		if s > scores[bi] {
			bi = i
		}
	}
	best := bi
	for i, pd := range periods {
		ratio := periods[bi] / pd
		k := math.Round(ratio)
		if k >= 2 && math.Abs(ratio-k) < 0.03*k && scores[i] >= 0.9*scores[bi] && pd < periods[best] {
			best = i
		}
	}
	return best
}

func fit1D(prof []float64, fixed, cmin, cmax int, wrap bool) (period, phase float64) {
	periods := candidatePeriods(len(prof), fixed, cmin, cmax, wrap)
	scores := make([]float64, len(periods))
	phases := make([]float64, len(periods))
	for i, pd := range periods {
		phases[i], scores[i] = bestPhase(prof, pd, wrap)
	}
	b := pickPeriod(periods, scores)
	return periods[b], phases[b]
}

// fitColumns fits a shared column spacing over several row profiles.
// Every profile gets its own phase (for a grid there is a single profile).
func fitColumns(profs [][]float64, fixed, cmin, cmax int, wrap bool) (float64, []float64) {
	n := len(profs[0])
	periods := candidatePeriods(n, fixed, cmin, cmax, wrap)
	scores := make([]float64, len(periods))
	for i, pd := range periods {
		for _, pr := range profs {
			_, s := bestPhase(pr, pd, wrap)
			scores[i] += s
		}
	}
	b := pickPeriod(periods, scores)
	phases := make([]float64, len(profs))
	for i, pr := range profs {
		phases[i], _ = bestPhase(pr, periods[b], wrap)
	}
	return periods[b], phases
}
