package web

import (
	"github.com/ArnobKumarSaha/halfband/internal/scoring"
	"github.com/ArnobKumarSaha/halfband/internal/store"
)

type landingData struct {
	Ruler    bandRuler
	Trend    moduleSummary
	Weak     []weakType
	Mistake  store.Mistake
	Progress []tick
}

var landing = exampleLog()

func exampleLog() landingData {
	full := func(m scoring.Module, day string, correct int) store.Attempt {
		return store.Attempt{Module: m, Source: "Practice test", TakenOn: day, Correct: correct, Total: scoring.FullTestMarks}
	}
	marked := func(m scoring.Module, day string, band float64) store.Attempt {
		return store.Attempt{Module: m, Source: "Practice task", TakenOn: day, Band: band}
	}
	attempts := map[scoring.Module][]store.Attempt{
		scoring.Listening: {full(scoring.Listening, "2026-10-04", 33)},
		scoring.Reading:   {full(scoring.Reading, "2026-10-05", 26)},
		scoring.Speaking:  {marked(scoring.Speaking, "2026-10-09", 7)},
		scoring.Writing: {
			marked(scoring.Writing, "2026-09-02", 5.5), marked(scoring.Writing, "2026-09-09", 5.5), marked(scoring.Writing, "2026-09-14", 6),
			marked(scoring.Writing, "2026-09-21", 5.5), marked(scoring.Writing, "2026-09-28", 6), marked(scoring.Writing, "2026-10-08", 6.5),
		},
	}
	return landingData{
		Ruler: newRuler(scoring.Modules, attempts, func(scoring.Module) float64 { return 7 }),
		Trend: summarise(scoring.Writing, attempts[scoring.Writing], 7),
		Weak: []weakType{
			{store.TypeCount{Module: scoring.Reading, Type: "True / False / Not Given", Count: 9}, 100},
			{store.TypeCount{Module: scoring.Reading, Type: "Matching headings", Count: 6}, 66},
			{store.TypeCount{Module: scoring.Listening, Type: "Map / plan / diagram", Count: 4}, 44},
		},
		Mistake:  store.Mistake{Mine: "less visitors", Correct: "fewer visitors", Repeats: 3},
		Progress: progressTicks(8, 20),
	}
}
