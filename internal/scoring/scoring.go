package scoring

import (
	"fmt"
	"math"
	"strconv"
)

type Module string

const (
	Listening Module = "listening"
	Reading   Module = "reading"
	Writing   Module = "writing"
	Speaking  Module = "speaking"
)

var Modules = []Module{Listening, Reading, Writing, Speaking}

func (m Module) Valid() bool {
	switch m {
	case Listening, Reading, Writing, Speaking:
		return true
	}
	return false
}

func (m Module) MarkedByCount() bool { return m == Listening || m == Reading }

func (m Module) Title() string {
	switch m {
	case Listening:
		return "Listening"
	case Reading:
		return "Reading"
	case Writing:
		return "Writing"
	case Speaking:
		return "Speaking"
	}
	return string(m)
}

func (m Module) Criteria() []string {
	switch m {
	case Writing:
		return []string{"Task achievement / response", "Coherence and cohesion", "Lexical resource", "Grammatical range and accuracy"}
	case Speaking:
		return []string{"Fluency and coherence", "Lexical resource", "Grammatical range and accuracy", "Pronunciation"}
	}
	return nil
}

const FullTestMarks = 40

type anchor struct {
	band, marks int
}

// Average marks out of 40, whole bands only. Academic Reading; General Training differs.
// https://ielts.org/take-a-test/your-results/ielts-scoring-in-detail
var anchors = map[Module][]anchor{
	Listening: {{5, 16}, {6, 23}, {7, 30}, {8, 35}},
	Reading:   {{5, 15}, {6, 23}, {7, 30}, {8, 35}},
}

func EstimateBand(m Module, correct, total int) string {
	table := anchors[m]
	if len(table) == 0 || total != FullTestMarks {
		return ""
	}
	if correct < table[0].marks {
		return fmt.Sprintf("below %d", table[0].band)
	}
	last := table[len(table)-1]
	if correct > last.marks {
		return fmt.Sprintf("%d or above", last.band)
	}
	for i, a := range table {
		if correct == a.marks {
			return strconv.Itoa(a.band)
		}
		if i+1 < len(table) && correct < table[i+1].marks {
			return fmt.Sprintf("%d–%d", a.band, table[i+1].band)
		}
	}
	return ""
}

// TargetMarks uses the whole band at or below the target, because no official figure exists for half bands.
func TargetMarks(m Module, target float64) (band, marks int, ok bool) {
	for _, a := range anchors[m] {
		if float64(a.band) <= target {
			band, marks, ok = a.band, a.marks, true
		}
	}
	return band, marks, ok
}

func nearestHalf(v float64) float64 { return math.Floor(v*2+0.5) / 2 }

// Overall rounds .25 up to the next half band and .75 up to the next whole band.
// https://ielts.idp.com/results/how-ielts-is-marked/band-score-calculator
func Overall(bands [4]float64) float64 {
	return nearestHalf((bands[0] + bands[1] + bands[2] + bands[3]) / 4)
}

func CriteriaBand(c [4]float64) float64 {
	for _, v := range c {
		if v == 0 {
			return 0
		}
	}
	return nearestHalf((c[0] + c[1] + c[2] + c[3]) / 4)
}

// WritingBand weights Task 2 twice as much as Task 1.
// https://ielts.org/take-a-test/test-types/ielts-academic-test/ielts-academic-format-writing
func WritingBand(task1, task2 float64) float64 { return nearestHalf((task1 + 2*task2) / 3) }

func ValidBand(b float64) bool { return b >= 0 && b <= 9 && b*2 == math.Trunc(b*2) }
