package web

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/ArnobKumarSaha/halfband/internal/scoring"
	"github.com/ArnobKumarSaha/halfband/internal/store"
)

const (
	chartHeight = 92.0
	chartPad    = 8.0
	topBand     = 9.0
	lowBand     = 4.0
)

type point struct {
	X, Y  float64
	Value string
	Label string
	Part  bool
}

type gridLine struct {
	Y     float64
	Label string
}

type moduleSummary struct {
	Module      scoring.Module
	Points      []point
	Line        string
	Area        string
	Grid        []gridLine
	TargetY     float64
	TargetLabel string
	HasTarget   bool
	Latest      string
	LatestNote  string
	LatestLabel string
	First, Last string
	HasParts    bool
}

func summarise(m scoring.Module, attempts []store.Attempt, target float64) moduleSummary {
	out := moduleSummary{Module: m}
	var plotted []store.Attempt
	lo, hi := lowBand, topBand
	for _, a := range attempts {
		if (m.MarkedByCount() && a.Total > 0) || (!m.MarkedByCount() && a.BandValue() > 0) {
			plotted = append(plotted, a)
			lo = min(lo, math.Floor(a.BandValue()))
		}
	}
	if m.MarkedByCount() {
		lo, hi = 0, 100
		for _, v := range []float64{100, 50, 0} {
			out.Grid = append(out.Grid, gridLine{chartY(v, lo, hi), fmt.Sprintf("%.0f%%", v)})
		}
		if band, marks, ok := scoring.TargetMarks(m, target); ok {
			out.HasTarget = true
			out.TargetY = chartY(100*float64(marks)/scoring.FullTestMarks, lo, hi)
			out.TargetLabel = fmt.Sprintf("%d/40, about band %d", marks, band)
		}
	} else {
		for v := hi; v >= lo; v -= 2 {
			out.Grid = append(out.Grid, gridLine{chartY(v, lo, hi), fmt.Sprintf("%.0f", v)})
		}
		if target >= lo {
			out.HasTarget = true
			out.TargetY = chartY(target, lo, hi)
			out.TargetLabel = fmt.Sprintf("your target, %.1f", target)
		}
	}

	var path []string
	for i, a := range plotted {
		x := 50.0
		if len(plotted) > 1 {
			x = float64(i) * 100 / float64(len(plotted)-1)
		}
		p := point{X: x, Label: a.Label() + ", " + formatDay(a.TakenOn)}
		if m.MarkedByCount() {
			p.Y = chartY(a.Percent(), lo, hi)
			p.Value = fmt.Sprintf("%d/%d (%.0f%%)", a.Correct, a.Total, a.Percent())
			p.Part = a.Total != scoring.FullTestMarks
			out.HasParts = out.HasParts || p.Part
		} else {
			p.Y = chartY(a.BandValue(), lo, hi)
			p.Value = fmt.Sprintf("Band %.1f", a.BandValue())
		}
		out.Points = append(out.Points, p)
		path = append(path, fmt.Sprintf("%.2f,%.1f", p.X, p.Y))
	}
	if len(plotted) > 1 {
		out.Line = strings.Join(path, " ")
		out.Area = fmt.Sprintf("0,%.1f %s 100,%.1f", chartHeight-chartPad, out.Line, chartHeight-chartPad)
		out.First, out.Last = shortDay(plotted[0].TakenOn), shortDay(plotted[len(plotted)-1].TakenOn)
	}

	if len(attempts) > 0 {
		last := attempts[len(attempts)-1]
		out.LatestLabel = last.Label()
		switch {
		case m.MarkedByCount() && last.Total > 0:
			out.Latest = fmt.Sprintf("%d/%d", last.Correct, last.Total)
			if e := last.Estimate(); e != "" {
				out.LatestNote = "band " + e + ", estimated"
			} else if last.Band > 0 {
				out.LatestNote = fmt.Sprintf("band %.1f, entered by you", last.Band)
			}
		default:
			out.Latest = fmt.Sprintf("%.1f", last.BandValue())
		}
	}
	return out
}

func shortDay(s string) string {
	t, err := time.Parse(dateLayout, s)
	if err != nil {
		return s
	}
	return t.Format("2 Jan")
}

func chartY(v, lo, hi float64) float64 {
	v = min(max(v, lo), hi)
	return chartHeight - chartPad - (v-lo)/(hi-lo)*(chartHeight-2*chartPad)
}

type tick struct {
	X     float64
	Whole bool
	On    bool
	Label string
}

type bandRow struct {
	Module    scoring.Module
	Has       bool
	Range     bool
	Estimated bool
	From, To  float64
	Width     float64
	Value     string
	Note      string
	Target    string
	TargetX   float64
	HasTarget bool
	Ticks     []tick
}

type bandRuler struct {
	Ticks []tick
	Rows  []bandRow
}

// bandRange returns equal ends for a single band. Listening and Reading estimates stay a range,
// because no official marks exist for half bands.
func bandRange(a store.Attempt) (from, to float64, text string, ok bool) {
	if v := a.BandValue(); v > 0 {
		return v, v, fmt.Sprintf("%.1f", v), true
	}
	e := a.Estimate()
	if e == "" {
		return 0, 0, "", false
	}
	if rest, found := strings.CutPrefix(e, "below "); found {
		to, err := strconv.ParseFloat(rest, 64)
		return 0, to, "Below " + rest, err == nil
	}
	if rest, found := strings.CutSuffix(e, " or above"); found {
		from, err := strconv.ParseFloat(rest, 64)
		return from, topBand, rest + "+", err == nil
	}
	first, second, found := strings.Cut(e, "–")
	if !found {
		second = first
	}
	from, err1 := strconv.ParseFloat(first, 64)
	to, err2 := strconv.ParseFloat(second, 64)
	return from, to, e, err1 == nil && err2 == nil
}

func targetNote(from, to, target float64, estimated bool) string {
	switch {
	case target == 0:
		return ""
	case from >= target:
		return "at target"
	case from == to && !estimated:
		return fmt.Sprintf("%.1f to go", target-from)
	case to <= target:
		return "below target"
	}
	return "around target"
}

func newRuler(modules []scoring.Module, attempts map[scoring.Module][]store.Attempt, target func(scoring.Module) float64) bandRuler {
	lo := lowBand
	for _, m := range modules {
		if t := target(m); t > 0 {
			lo = min(lo, math.Floor(t))
		}
		for _, a := range attempts[m] {
			if from, _, _, ok := bandRange(a); ok && from > 0 {
				lo = min(lo, math.Floor(from))
			}
		}
	}
	at := func(v float64) float64 { return 100 * (max(v, lo) - lo) / (topBand - lo) }
	var out bandRuler
	for v := lo; v <= topBand; v += 0.5 {
		t := tick{X: at(v), Whole: v == math.Trunc(v)}
		if t.Whole {
			t.Label = fmt.Sprintf("%.0f", v)
		}
		out.Ticks = append(out.Ticks, t)
	}
	for _, m := range modules {
		row := bandRow{Module: m, Ticks: out.Ticks}
		goal := target(m)
		if goal > 0 {
			row.HasTarget, row.Target, row.TargetX = true, fmt.Sprintf("%.1f", goal), at(goal)
		}
		list := attempts[m]
		for i := len(list) - 1; i >= 0; i-- {
			from, to, text, ok := bandRange(list[i])
			if !ok {
				continue
			}
			estimated := list[i].BandValue() == 0
			row.Has, row.Value, row.Estimated = true, text, estimated
			row.From, row.To, row.Range = at(from), at(to), from != to
			row.Width = row.To - row.From
			row.Note = targetNote(from, to, goal, estimated)
			if estimated {
				row.Note = strings.TrimSuffix("estimate, "+row.Note, ", ")
			}
			break
		}
		if !row.Has {
			row.Note = "no band yet"
			if m.MarkedByCount() && len(list) > 0 {
				row.Note = "needs a full test"
			}
		}
		out.Rows = append(out.Rows, row)
	}
	return out
}

const maxProgressTicks = 60

func progressTicks(done, total int) []tick {
	n := min(total, maxProgressTicks)
	out := make([]tick, n)
	for i := range out {
		out[i] = tick{X: (float64(i) + 0.5) * 100 / float64(n), On: (i+1)*total <= done*n}
	}
	return out
}
