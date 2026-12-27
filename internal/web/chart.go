package web

import (
	"fmt"
	"strings"

	"github.com/ArnobKumarSaha/halfband/internal/scoring"
	"github.com/ArnobKumarSaha/halfband/internal/store"
)

const (
	chartWidth  = 300.0
	chartHeight = 96.0
	chartPad    = 8.0
)

type point struct {
	X, Y  float64
	Value string
	Label string
}

type moduleSummary struct {
	Module      scoring.Module
	Points      []point
	Line        string
	TargetY     float64
	TargetLabel string
	HasTarget   bool
	Latest      string
	LatestNote  string
	LatestLabel string
	TopLabel    string
	BottomLabel string
}

func summarise(m scoring.Module, attempts []store.Attempt, target float64) moduleSummary {
	out := moduleSummary{Module: m}
	lo, hi := 4.0, 9.0
	out.TopLabel, out.BottomLabel = "9", "4"
	if m.MarkedByCount() {
		lo, hi = 0, 100
		out.TopLabel, out.BottomLabel = "100%", "0%"
		if band, marks, ok := scoring.TargetMarks(m, target); ok {
			out.HasTarget = true
			out.TargetY = chartY(100*float64(marks)/scoring.FullTestMarks, lo, hi)
			out.TargetLabel = fmt.Sprintf("Dashed line: %d/40, about band %d", marks, band)
		}
	} else if target >= lo {
		out.HasTarget = true
		out.TargetY = chartY(target, lo, hi)
		out.TargetLabel = fmt.Sprintf("Dashed line: your target, %.1f", target)
	}

	var plotted []store.Attempt
	for _, a := range attempts {
		if (m.MarkedByCount() && a.Total > 0) || (!m.MarkedByCount() && a.BandValue() > 0) {
			plotted = append(plotted, a)
		}
	}
	var path []string
	for i, a := range plotted {
		x := chartWidth / 2
		if len(plotted) > 1 {
			x = chartPad + float64(i)*(chartWidth-2*chartPad)/float64(len(plotted)-1)
		}
		p := point{X: x, Label: a.Label() + ", " + a.TakenOn}
		if m.MarkedByCount() {
			p.Y = chartY(a.Percent(), lo, hi)
			p.Value = fmt.Sprintf("%d/%d (%.0f%%)", a.Correct, a.Total, a.Percent())
		} else {
			p.Y = chartY(a.BandValue(), lo, hi)
			p.Value = fmt.Sprintf("Band %.1f", a.BandValue())
		}
		out.Points = append(out.Points, p)
		path = append(path, fmt.Sprintf("%.1f,%.1f", p.X, p.Y))
	}
	out.Line = strings.Join(path, " ")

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

func chartY(v, lo, hi float64) float64 {
	v = min(max(v, lo), hi)
	return chartHeight - chartPad - (v-lo)/(hi-lo)*(chartHeight-2*chartPad)
}
