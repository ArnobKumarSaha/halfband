package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/ArnobKumarSaha/halfband/internal/markdown"
	"github.com/ArnobKumarSaha/halfband/internal/scoring"
	"github.com/ArnobKumarSaha/halfband/internal/store"
)

type kindName struct{ Value, Label string }

var itemKinds = []kindName{{"vocab", "Word"}, {"phrase", "Phrase"}, {"structure", "Sentence structure"}}

var questionTypes = []string{
	"Multiple choice", "Matching", "Matching headings", "Matching information", "Matching features", "Sentence endings",
	"True / False / Not Given", "Yes / No / Not Given", "Map / plan / diagram", "Form / note / table completion",
	"Summary completion", "Sentence completion", "Flow-chart completion", "Short answer", "Other",
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	_, ok, err := s.currentUser(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if ok {
		s.requireUser(s.dashboard)(w, r)
		return
	}
	s.render(w, r, http.StatusOK, "landing", page{Title: "Halfband", Data: landing})
}

func (s *Server) about(w http.ResponseWriter, r *http.Request) {
	show := func(w http.ResponseWriter, r *http.Request) {
		s.render(w, r, http.StatusOK, "about", page{Title: "About and privacy"})
	}
	if _, ok, err := s.currentUser(r); err == nil && ok {
		s.requireUser(func(w http.ResponseWriter, r *http.Request, _ store.User) { show(w, r) })(w, r)
		return
	}
	show(w, r)
}

type weakType struct {
	store.TypeCount
	Percent int
}

type dashboardData struct {
	Queue    store.QueueCounts
	DaysLeft int
	HasExam  bool
	Progress reviewProgress
	Ruler    bandRuler
	Modules  []moduleSummary
	Weak     []weakType
	Repeated []store.Mistake
	Empty    bool
}

type reviewProgress struct {
	Done, Total int
	Ticks       []tick
}

func (s *Server) reviewProgress(r *http.Request, u store.User, q store.QueueCounts) (reviewProgress, error) {
	done, err := s.store.ReviewedToday(r.Context(), u)
	total := done + q.Left()
	return reviewProgress{done, total, progressTicks(done, total)}, err
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request, u store.User) {
	const chartPoints, weakDays, listSize = 12, 60, 4
	ctx := r.Context()
	var d dashboardData
	var err error
	d.DaysLeft, d.HasExam = u.DaysLeft()
	if d.Queue, err = s.store.Queue(ctx, u); err != nil {
		s.fail(w, r, err)
		return
	}
	if d.Progress, err = s.reviewProgress(r, u, d.Queue); err != nil {
		s.fail(w, r, err)
		return
	}
	d.Empty = d.Queue.Total == 0
	byModule := map[scoring.Module][]store.Attempt{}
	for _, m := range scoring.Modules {
		attempts, err := s.store.Attempts(ctx, u.ID, m, chartPoints, 0)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		d.Empty = d.Empty && len(attempts) == 0
		slices.Reverse(attempts)
		byModule[m] = attempts
		d.Modules = append(d.Modules, summarise(m, attempts, u.Target(m)))
	}
	d.Ruler = newRuler(scoring.Modules, byModule, u.Target)
	weak, err := s.store.WeakTypes(ctx, u.ID, u.Now().AddDate(0, 0, -weakDays).Format(dateLayout), listSize)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, t := range weak {
		d.Weak = append(d.Weak, weakType{t, 100 * t.Count / weak[0].Count})
	}
	if d.Repeated, err = s.store.Mistakes(ctx, u.ID, "", "", listSize, 0); err != nil {
		s.fail(w, r, err)
		return
	}
	d.Repeated = slices.DeleteFunc(d.Repeated, func(m store.Mistake) bool { return m.Repeats < 2 })
	s.render(w, r, http.StatusOK, "dashboard", page{Title: "Today", Nav: "home", Data: d})
}

type practiceForm struct {
	Attempt  store.Attempt
	Ruler    bandRuler
	Mistakes []store.Mistake
}

func (s *Server) practiceList(w http.ResponseWriter, r *http.Request, u store.User) {
	m := moduleFilter(r)
	rows, err := s.store.Attempts(r.Context(), u.ID, m, pageSize+1, offset(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rows, p := paginate(r, rows)
	s.render(w, r, http.StatusOK, "practice", page{Title: "Practice log", Nav: "practice",
		Data: map[string]any{"Rows": rows, "Module": m, "Pager": p}})
}

func (s *Server) practiceNew(w http.ResponseWriter, r *http.Request, u store.User) {
	a := store.Attempt{Module: moduleFilter(r), TakenOn: u.Today()}
	if a.Module == "" {
		a.Module = scoring.Listening
	}
	if last, err := s.store.Attempts(r.Context(), u.ID, a.Module, 1, 0); err != nil {
		s.fail(w, r, err)
		return
	} else if len(last) == 1 {
		a.Source, a.Test = last[0].Source, last[0].Test
	}
	s.render(w, r, http.StatusOK, "practice_form", page{Title: "Log practice", Nav: "practice", Data: practiceForm{Attempt: a}})
}

func (s *Server) practiceEdit(w http.ResponseWriter, r *http.Request, u store.User) {
	a, err := s.store.Attempt(r.Context(), u.ID, pathID(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	mistakes, err := s.store.MistakesFor(r.Context(), u.ID, a.ID, 0)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ruler := newRuler([]scoring.Module{a.Module}, map[scoring.Module][]store.Attempt{a.Module: {a}}, u.Target)
	s.render(w, r, http.StatusOK, "practice_form", page{Title: "Practice entry", Nav: "practice", Data: practiceForm{a, ruler, mistakes}})
}

func (s *Server) practiceSave(w http.ResponseWriter, r *http.Request, u store.User) {
	f := &formReader{r: r}
	a := store.Attempt{ID: f.id("id"), Module: f.module("module"), Source: f.text("source"), Test: f.text("test"), Part: f.text("part"),
		TakenOn: f.date("taken_on", "Date"), Minutes: f.integer("minutes", "Minutes", 0, 600), Band: f.bandScore("band", "Band"), Notes: f.text("notes")}
	if a.Source == "" {
		f.problem("Add a book or source, for example Cambridge 12.")
	}
	if a.Module.MarkedByCount() {
		a.Correct = f.integer("correct", "Correct answers", 0, scoring.FullTestMarks)
		a.Total = f.integer("total", "Total questions", 1, scoring.FullTestMarks)
		if a.Correct > a.Total {
			f.problem("Correct answers can't be more than the total.")
		}
		if a.Total == 0 && a.Band == 0 {
			f.problem("Add a score, for example 8 out of 10, or a band.")
		}
		s.readWrong(f, &a)
	} else if a.Module.Valid() {
		for i, name := range a.Module.Criteria() {
			a.Criteria[i] = f.bandScore(fmt.Sprintf("%s_c%d", a.Module, i+1), name)
		}
		if a.BandValue() == 0 {
			f.problem("Add a band, or all four criterion scores.")
		}
	}
	if len(f.errs) == 0 {
		id, err := s.store.SaveAttempt(r.Context(), u.ID, a)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/practice/%d?ok=saved", id), http.StatusSeeOther)
		return
	}
	s.render(w, r, http.StatusUnprocessableEntity, "practice_form", page{Title: "Log practice", Nav: "practice", Error: f.message(), Data: practiceForm{Attempt: a}})
}

func (s *Server) readWrong(f *formReader, a *store.Attempt) {
	numbers, types := f.r.Form["wrong_no"], f.r.Form["wrong_type"]
	seen := map[int]bool{}
	for i, raw := range numbers {
		raw = strings.TrimSpace(raw)
		if raw == "" || i >= len(types) {
			continue
		}
		var n int
		if _, err := fmt.Sscanf(raw, "%d", &n); err != nil || n < 1 || n > scoring.FullTestMarks {
			f.problem("Question numbers go from 1 to 40.")
			continue
		}
		if seen[n] {
			f.problem(fmt.Sprintf("Question %d is listed twice.", n))
			continue
		}
		seen[n] = true
		t := types[i]
		if !slices.Contains(questionTypes, t) {
			t = "Other"
		}
		a.Wrong = append(a.Wrong, store.WrongAnswer{Question: n, Type: t})
	}
	if a.Total >= a.Correct && a.Total > 0 && len(a.Wrong) > a.Total-a.Correct {
		f.problem(fmt.Sprintf("You listed %d wrong questions, but the score leaves only %d wrong.", len(a.Wrong), a.Total-a.Correct))
	}
}

type errorForm struct {
	Mistake store.Mistake
	Rules   []store.Rule
	Paused  bool
}

func (s *Server) errorList(w http.ResponseWriter, r *http.Request, u store.User) {
	m, q := moduleFilter(r), field(r, "q")
	rows, err := s.store.Mistakes(r.Context(), u.ID, m, q, pageSize+1, offset(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rows, p := paginate(r, rows)
	s.render(w, r, http.StatusOK, "errors", page{Title: "Error log", Nav: "errors",
		Data: map[string]any{"Rows": rows, "Module": m, "Query": q, "Pager": p}})
}

func (s *Server) showErrorForm(w http.ResponseWriter, r *http.Request, u store.User, status int, m store.Mistake, problem string) {
	d := errorForm{Mistake: m}
	var err error
	if d.Rules, err = s.store.Rules(r.Context(), u.ID, ""); err != nil {
		s.fail(w, r, err)
		return
	}
	title := "Add an error"
	if m.ID != 0 {
		title = "Edit error"
		if d.Paused, err = s.store.CardPaused(r.Context(), u.ID, "error", m.ID); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.render(w, r, status, "error_form", page{Title: title, Nav: "errors", Error: problem, Data: d})
}

func (s *Server) errorNew(w http.ResponseWriter, r *http.Request, u store.User) {
	m := store.Mistake{Module: moduleFilter(r)}
	if m.Module == "" {
		m.Module = scoring.Writing
	}
	f := &formReader{r: r}
	if id := f.id("attempt"); id != 0 {
		a, err := s.store.Attempt(r.Context(), u.ID, id)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		m.AttemptID, m.Module, m.Source = a.ID, a.Module, a.Label()
		if no := f.integer("question", "Question", 1, scoring.FullTestMarks); no != 0 {
			m.Source += fmt.Sprintf(" · Q%d", no)
			for _, wrong := range a.Wrong {
				if wrong.Question == no {
					m.Type = wrong.Type
				}
			}
		}
	}
	s.showErrorForm(w, r, u, http.StatusOK, m, "")
}

func (s *Server) errorEdit(w http.ResponseWriter, r *http.Request, u store.User) {
	m, err := s.store.Mistake(r.Context(), u.ID, pathID(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.showErrorForm(w, r, u, http.StatusOK, m, "")
}

func (s *Server) errorSave(w http.ResponseWriter, r *http.Request, u store.User) {
	f := &formReader{r: r}
	m := store.Mistake{ID: f.id("id"), Module: f.module("module"), Mine: f.text("mine"), Correct: f.text("correct"), Type: f.text("type"),
		Why: f.text("why"), Lesson: f.text("lesson"), Source: f.text("source"), LastSeen: u.Today(), AttemptID: f.id("attempt_id"), RuleID: f.id("rule_id")}
	if m.Mine == "" || m.Correct == "" {
		f.problem("Fill in both what you wrote and the correction.")
	}
	if len(f.errs) > 0 {
		s.showErrorForm(w, r, u, http.StatusUnprocessableEntity, m, f.message())
		return
	}
	if _, err := s.store.SaveMistake(r.Context(), u.ID, m); err != nil {
		s.fail(w, r, err)
		return
	}
	if m.AttemptID != 0 {
		http.Redirect(w, r, fmt.Sprintf("/practice/%d?ok=saved", m.AttemptID), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/errors?ok=saved", http.StatusSeeOther)
}

func (s *Server) errorRepeat(w http.ResponseWriter, r *http.Request, u store.User) {
	if err := s.store.RepeatMistake(r.Context(), u.ID, pathID(r), u.Today()); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/errors?ok=repeated", http.StatusSeeOther)
}

type itemForm struct {
	Item   store.Item
	Topics []string
	Paused bool
	Bulk   string
}

func (s *Server) libraryList(w http.ResponseWriter, r *http.Request, u store.User) {
	kind, topic, q := field(r, "kind"), field(r, "topic"), field(r, "q")
	rows, err := s.store.Items(r.Context(), u.ID, kind, topic, q, pageSize+1, offset(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	topics, err := s.store.Topics(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rows, p := paginate(r, rows)
	s.render(w, r, http.StatusOK, "library", page{Title: "Library", Nav: "library",
		Data: map[string]any{"Rows": rows, "Kind": kind, "Topic": topic, "Topics": topics, "Query": q, "Pager": p}})
}

func (s *Server) showItemForm(w http.ResponseWriter, r *http.Request, u store.User, status int, d itemForm, problem string) {
	var err error
	if d.Topics, err = s.store.Topics(r.Context(), u.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	title := "Add to library"
	if d.Item.ID != 0 {
		title = "Edit entry"
		if d.Paused, err = s.store.CardPaused(r.Context(), u.ID, "item", d.Item.ID); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.render(w, r, status, "library_form", page{Title: title, Nav: "library", Error: problem, Data: d})
}

func (s *Server) libraryNew(w http.ResponseWriter, r *http.Request, u store.User) {
	kind := field(r, "kind")
	if !validKind(kind) {
		kind = "vocab"
	}
	s.showItemForm(w, r, u, http.StatusOK, itemForm{Item: store.Item{Kind: kind, Topic: field(r, "topic")}}, "")
}

func (s *Server) libraryEdit(w http.ResponseWriter, r *http.Request, u store.User) {
	i, err := s.store.Item(r.Context(), u.ID, pathID(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.showItemForm(w, r, u, http.StatusOK, itemForm{Item: i}, "")
}

func validKind(k string) bool {
	return slices.ContainsFunc(itemKinds, func(n kindName) bool { return n.Value == k })
}

func (s *Server) librarySave(w http.ResponseWriter, r *http.Request, u store.User) {
	f := &formReader{r: r}
	i := store.Item{ID: f.id("id"), Kind: f.text("kind"), Text: f.text("text"), Meaning: f.text("meaning"), Example: f.text("example"),
		Synonyms: f.text("synonyms"), Antonyms: f.text("antonyms"), Collocations: f.text("collocations"), Note: f.text("note"), Topic: f.text("topic")}
	if i.Text == "" {
		f.problem("Type the word, phrase or structure.")
	}
	if !validKind(i.Kind) {
		f.problem("Choose word, phrase or sentence structure.")
	}
	if len(f.errs) == 0 {
		_, err := s.store.SaveItem(r.Context(), u.ID, i)
		switch {
		case errors.Is(err, store.ErrDuplicate):
			f.problem(fmt.Sprintf("“%s” is already in your library.", i.Text))
		case err != nil:
			s.fail(w, r, err)
			return
		case f.text("then") == "another":
			http.Redirect(w, r, "/library/new?ok=added&kind="+i.Kind, http.StatusSeeOther)
			return
		default:
			http.Redirect(w, r, "/library?ok=saved", http.StatusSeeOther)
			return
		}
	}
	s.showItemForm(w, r, u, http.StatusUnprocessableEntity, itemForm{Item: i}, f.message())
}

func (s *Server) libraryBulk(w http.ResponseWriter, r *http.Request, u store.User) {
	const maxLines = 500
	kind, topic := field(r, "kind"), field(r, "topic")
	raw := r.FormValue("lines")
	d := itemForm{Item: store.Item{Kind: kind, Topic: topic}, Bulk: raw}
	if !validKind(kind) || strings.TrimSpace(raw) == "" {
		s.showItemForm(w, r, u, http.StatusUnprocessableEntity, d, "Paste at least one line and choose a type.")
		return
	}
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	if len(lines) > maxLines {
		s.showItemForm(w, r, u, http.StatusUnprocessableEntity, d, fmt.Sprintf("Paste at most %d lines at a time.", maxLines))
		return
	}
	added, skipped := 0, 0
	for _, line := range lines {
		if strings.TrimSpace(line) == "" || markdown.IsDivider(line) {
			continue
		}
		cells := markdown.SplitRow(strings.ReplaceAll(line, "\t", "|"))
		i := store.Item{Kind: kind, Topic: topic, Text: clip(markdown.Cell(cells, 0)), Meaning: clip(markdown.Cell(cells, 1)), Example: clip(markdown.Cell(cells, 2))}
		if i.Text == "" {
			continue
		}
		switch _, err := s.store.SaveItem(r.Context(), u.ID, i); {
		case errors.Is(err, store.ErrDuplicate):
			skipped++
		case err != nil:
			s.fail(w, r, err)
			return
		default:
			added++
		}
	}
	s.render(w, r, http.StatusOK, "message", page{Title: "Added to your library", Nav: "library",
		Data: fmt.Sprintf("%d added. %d skipped because they were already there.", added, skipped)})
}

type ruleForm struct {
	Rule     store.Rule
	Mistakes []store.Mistake
	Paused   bool
}

type ruleGroup struct {
	Title    string
	Rules    []store.Rule
	Official []officialRule
	Open     bool
}

func (g ruleGroup) Count() int { return len(g.Rules) + len(g.Official) }

func (s *Server) ruleList(w http.ResponseWriter, r *http.Request, u store.User) {
	m := moduleFilter(r)
	rules, err := s.store.Rules(r.Context(), u.ID, m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	const openAll = 12
	total := len(rules)
	var groups []ruleGroup
	for _, module := range append([]scoring.Module{""}, scoring.Modules...) {
		g := ruleGroup{Title: "General"}
		if module != "" {
			g.Title = module.Title()
		}
		for _, rule := range rules {
			if rule.Module == module {
				g.Rules = append(g.Rules, rule)
			}
		}
		for _, o := range s.official {
			saved := slices.ContainsFunc(rules, func(x store.Rule) bool { return x.Title == o.Title && x.Module == o.Module })
			if o.Module == module && (m == "" || m == module) && !saved {
				g.Official = append(g.Official, o)
			}
		}
		if g.Count() > 0 {
			total += len(g.Official)
			groups = append(groups, g)
		}
	}
	for i := range groups {
		groups[i].Open = m != "" || total <= openAll
	}
	s.render(w, r, http.StatusOK, "rules", page{Title: "Rules", Nav: "rules", Data: map[string]any{"Own": len(rules) > 0, "Groups": groups, "Module": m}})
}

func (s *Server) showRuleForm(w http.ResponseWriter, r *http.Request, u store.User, status int, rule store.Rule, problem string) {
	d := ruleForm{Rule: rule}
	title := "Write a rule"
	if rule.ID != 0 {
		title = "Edit rule"
		var err error
		if d.Mistakes, err = s.store.MistakesFor(r.Context(), u.ID, 0, rule.ID); err != nil {
			s.fail(w, r, err)
			return
		}
		if d.Paused, err = s.store.CardPaused(r.Context(), u.ID, "rule", rule.ID); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.render(w, r, status, "rule_form", page{Title: title, Nav: "rules", Error: problem, Data: d})
}

func (s *Server) ruleNew(w http.ResponseWriter, r *http.Request, u store.User) {
	s.showRuleForm(w, r, u, http.StatusOK, store.Rule{Kind: "mine", Module: moduleFilter(r)}, "")
}

func (s *Server) ruleEdit(w http.ResponseWriter, r *http.Request, u store.User) {
	rule, err := s.store.Rule(r.Context(), u.ID, pathID(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.showRuleForm(w, r, u, http.StatusOK, rule, "")
}

func (s *Server) ruleSave(w http.ResponseWriter, r *http.Request, u store.User) {
	f := &formReader{r: r}
	rule := store.Rule{ID: f.id("id"), Kind: f.text("kind"), Module: scoring.Module(f.text("module")), Title: f.text("title"), Body: f.text("body"), SourceURL: f.text("source_url")}
	if rule.Title == "" {
		f.problem("Write the rule in one line.")
	}
	if rule.Module != "" && !rule.Module.Valid() {
		f.problem("Choose a module, or leave it as General.")
	}
	if !slices.Contains([]string{"official", "tip", "mine"}, rule.Kind) {
		f.problem("Choose where the rule comes from.")
	}
	isLink := strings.HasPrefix(rule.SourceURL, "https://") || strings.HasPrefix(rule.SourceURL, "http://")
	if rule.Kind == "official" && !isLink {
		f.problem("An official rule needs a link to its source.")
	}
	if len(f.errs) == 0 {
		_, err := s.store.SaveRule(r.Context(), u.ID, rule)
		if err == nil {
			http.Redirect(w, r, "/rules?ok=saved", http.StatusSeeOther)
			return
		}
		if !errors.Is(err, store.ErrDuplicate) {
			s.fail(w, r, err)
			return
		}
		f.problem("You already have a rule with this title.")
	}
	s.showRuleForm(w, r, u, http.StatusUnprocessableEntity, rule, f.message())
}

func (s *Server) ruleAdopt(w http.ResponseWriter, r *http.Request, u store.User) {
	for _, o := range s.official {
		if o.Slug != r.PathValue("slug") {
			continue
		}
		rule := o.Rule
		rule.Kind = "official"
		if _, err := s.store.SaveRule(r.Context(), u.ID, rule); err != nil && !errors.Is(err, store.ErrDuplicate) {
			s.fail(w, r, err)
			return
		}
		http.Redirect(w, r, "/rules?ok=saved", http.StatusSeeOther)
		return
	}
	s.fail(w, r, store.ErrNotFound)
}

type reviewData struct {
	Card    store.Card
	Queue   store.QueueCounts
	Item    store.Item
	Mistake store.Mistake
	Rule    store.Rule
	Cloze   string

	Progress reviewProgress
	Steps    []tick
	NextDue  string
}

var wordRe = regexp.MustCompile(`[\p{L}'’-]+`)

// cloze hides the target in its example. It returns "" when the target can't be found, because showing
// the example unhidden would give the answer away.
func cloze(target, example string) string {
	words := wordRe.FindAllString(target, -1)
	if example == "" || len(words) == 0 {
		return ""
	}
	for i, w := range words {
		words[i] = regexp.QuoteMeta(w) + `\p{L}*`
	}
	re, err := regexp.Compile(`(?i)(^|[^\p{L}])` + strings.Join(words, `[\s-]+`))
	if err != nil || !re.MatchString(example) {
		return ""
	}
	return re.ReplaceAllString(example, "${1}_____")
}

func (s *Server) review(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	var d reviewData
	var err error
	if d.Queue, err = s.store.Queue(ctx, u); err == nil {
		d.Card, err = s.store.NextCard(ctx, u, d.Queue)
	}
	if err == nil || errors.Is(err, store.ErrNotFound) {
		var countErr error
		if d.Progress, countErr = s.reviewProgress(r, u, d.Queue); countErr != nil {
			s.fail(w, r, countErr)
			return
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		s.render(w, r, http.StatusOK, "review_done", page{Title: "Review", Nav: "review", Data: d})
		return
	}
	if err == nil {
		d.NextDue = store.NextDue(d.Card.ID, d.Card.Step, u.Today(), u.ExamDate)
		d.Steps = progressTicks(d.Card.Step, store.ReviewSteps)
		switch d.Card.Type {
		case "item":
			d.Item, err = s.store.Item(ctx, u.ID, d.Card.TargetID)
			d.Cloze = cloze(d.Item.Text, d.Item.Example)
		case "error":
			d.Mistake, err = s.store.Mistake(ctx, u.ID, d.Card.TargetID)
		case "rule":
			d.Rule, err = s.store.Rule(ctx, u.ID, d.Card.TargetID)
		}
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "review", page{Title: "Review", Nav: "review", Data: d})
}

func (s *Server) reviewGrade(w http.ResponseWriter, r *http.Request, u store.User) {
	var err error
	switch r.FormValue("result") {
	case "good":
		err = s.store.Grade(r.Context(), u, pathID(r), true)
	case "again":
		err = s.store.Grade(r.Context(), u, pathID(r), false)
	case "pause":
		err = s.store.PauseCard(r.Context(), u.ID, pathID(r))
	default:
		http.Error(w, "Unknown answer.", http.StatusBadRequest)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/review", http.StatusSeeOther)
}

func (s *Server) reviewResume(w http.ResponseWriter, r *http.Request, u store.User) {
	back := map[string]string{"item": "/library", "error": "/errors", "rule": "/rules"}[r.PathValue("target")]
	if back == "" {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	if err := s.store.ResumeCard(r.Context(), u.ID, r.PathValue("target"), pathID(r)); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, back+"?ok=resumed", http.StatusSeeOther)
}

type markingData struct {
	Task, Prompt, Essay string
	Output              string
	Words, Minimum      int
	Feedback            string
	Found               []foundMistake
}

type foundMistake struct {
	store.Mistake
	ExistingID int64
}

func (s *Server) showMarking(w http.ResponseWriter, r *http.Request, status int, d markingData, problem string) {
	if d.Task == "" {
		d.Task = "2"
	}
	s.render(w, r, status, "marking", page{Title: "Essay marking", Nav: "marking", Error: problem, Data: d})
}

func (s *Server) marking(w http.ResponseWriter, r *http.Request, _ store.User) {
	s.showMarking(w, r, http.StatusOK, markingData{}, "")
}

func (s *Server) markingPrompt(w http.ResponseWriter, r *http.Request, u store.User) {
	d := markingData{Task: field(r, "task"), Prompt: field(r, "prompt"), Essay: field(r, "essay")}
	if d.Task != "1" && d.Task != "2" || d.Prompt == "" || d.Essay == "" {
		s.showMarking(w, r, http.StatusUnprocessableEntity, d, "Add both the question and your essay.")
		return
	}
	top, err := s.store.Mistakes(r.Context(), u.ID, scoring.Writing, "", 15, 0)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d.Words = countWords(d.Essay)
	d.Minimum = map[string]int{"1": 150, "2": 250}[d.Task]
	d.Output = buildPrompt(d, top)
	s.showMarking(w, r, http.StatusOK, d, "")
}

func countWords(s string) int {
	return len(strings.FieldsFunc(s, func(c rune) bool { return unicode.IsSpace(c) || c == '—' || c == '–' }))
}

func buildPrompt(d markingData, known []store.Mistake) string {
	first := "Task Response"
	if d.Task == "1" {
		first = "Task Achievement"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Mark this IELTS Academic Writing Task %s answer as a strict examiner. Use the public band descriptors.\n\n", d.Task)
	fmt.Fprintf(&b, "1. Give a band and a one-line reason for each: %s, Coherence and Cohesion, Lexical Resource, Grammatical Range and Accuracy. Then give the overall band and say that it is an estimate.\n", first)
	b.WriteString("2. Name the single change that would raise the score most.\n3. Rewrite only my 2 or 3 weakest sentences.\n4. Say which of my known errors I repeated.\n")
	b.WriteString("5. End with the heading ERROR LOG ADDITIONS and a markdown table with exactly these columns:\n\n| My text | Correction | Type | Why |\n|---|---|---|---|\n\n")
	fmt.Fprintf(&b, "Word count: %d (minimum %d).\n", d.Words, d.Minimum)
	if len(known) > 0 {
		b.WriteString("\nMy known errors:\n")
		for _, m := range known {
			fmt.Fprintf(&b, "- %s → %s (seen %d×)\n", m.Mine, m.Correct, m.Repeats)
		}
	}
	fmt.Fprintf(&b, "\nQuestion:\n%s\n\nMy answer:\n%s\n", d.Prompt, d.Essay)
	return b.String()
}

func parseFeedback(text string, module scoring.Module, source string) []store.Mistake {
	if i := strings.LastIndex(strings.ToUpper(text), "ERROR LOG ADDITIONS"); i >= 0 && i <= len(text) {
		text = text[i:]
	}
	var out []store.Mistake
	for _, t := range markdown.Tables(text) {
		mine, correct, kind, why := t.Column("my text", "mine", "you wrote"), t.Column("correction", "correct"), t.Column("type"), t.Column("why", "reason")
		if len(t.Header) == 0 {
			mine, correct, kind, why = 0, 1, 2, 3
		}
		if mine < 0 || correct < 0 {
			continue
		}
		for _, row := range t.Rows {
			m := store.Mistake{Module: module, Source: source, Mine: clip(markdown.Cell(row, mine)), Correct: clip(markdown.Cell(row, correct)),
				Type: clip(markdown.Cell(row, kind)), Why: clip(markdown.Cell(row, why))}
			if m.Mine != "" && m.Correct != "" {
				out = append(out, m)
			}
		}
	}
	return out
}

func (s *Server) markingPreview(w http.ResponseWriter, r *http.Request, u store.User) {
	d := markingData{Feedback: r.FormValue("feedback")}
	for _, m := range parseFeedback(d.Feedback, scoring.Writing, "") {
		id, err := s.store.FindMistake(r.Context(), u.ID, m)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.fail(w, r, err)
			return
		}
		d.Found = append(d.Found, foundMistake{m, id})
	}
	if len(d.Found) == 0 {
		s.showMarking(w, r, http.StatusUnprocessableEntity, d, "No error table found. The feedback needs a table with the columns My text, Correction, Type and Why.")
		return
	}
	s.showMarking(w, r, http.StatusOK, d, "")
}

func (s *Server) markingImport(w http.ResponseWriter, r *http.Request, u store.User) {
	for _, n := range r.Form["pick"] {
		f := &formReader{r: r}
		m := store.Mistake{Module: scoring.Writing, Mine: f.text("mine_" + n), Correct: f.text("correct_" + n), Type: f.text("type_" + n),
			Why: f.text("why_" + n), LastSeen: u.Today()}
		if m.Mine == "" || m.Correct == "" {
			continue
		}
		id, err := s.store.FindMistake(r.Context(), u.ID, m)
		switch {
		case err == nil:
			err = s.store.RepeatMistake(r.Context(), u.ID, id, u.Today())
		case errors.Is(err, store.ErrNotFound):
			_, err = s.store.SaveMistake(r.Context(), u.ID, m)
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
	}
	http.Redirect(w, r, "/errors?ok=imported", http.StatusSeeOther)
}

func (s *Server) settings(w http.ResponseWriter, r *http.Request, u store.User) {
	s.render(w, r, http.StatusOK, "settings", page{Title: "Settings", Nav: "settings", Data: u})
}

func (s *Server) settingsSave(w http.ResponseWriter, r *http.Request, u store.User) {
	f := &formReader{r: r}
	next := u
	next.NewPerDay = f.integer("new_per_day", "New cards a day", 0, 100)
	for i, m := range scoring.Modules {
		next.Targets[i] = f.bandScore("target_"+string(m), m.Title()+" target")
	}
	next.ExamDate = ""
	if f.text("exam_date") != "" {
		next.ExamDate = f.date("exam_date", "Exam date")
	}
	if tz := f.text("timezone"); validTimezone(tz) == tz {
		next.Timezone = tz
	} else {
		f.problem("Time zone must be a name such as Asia/Dhaka.")
	}
	if len(f.errs) > 0 {
		s.render(w, r, http.StatusUnprocessableEntity, "settings", page{Title: "Settings", Nav: "settings", Error: f.message(), Data: next})
		return
	}
	if err := s.store.UpdateSettings(r.Context(), next); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/settings?ok=saved", http.StatusSeeOther)
}

func (s *Server) settingsExport(w http.ResponseWriter, r *http.Request, u store.User) {
	data, err := s.store.Export(r.Context(), u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="halfband-%s.json"`, time.Now().UTC().Format(dateLayout)))
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(data); err != nil {
		slog.Error("write export", "err", err)
	}
}

func (s *Server) settingsDelete(w http.ResponseWriter, r *http.Request, u store.User) {
	ok, err := verifySecret(u.PasswordHash, r.FormValue("password"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !ok {
		s.render(w, r, http.StatusUnauthorized, "settings", page{Title: "Settings", Nav: "settings", Error: "That password is wrong. Your account was not deleted.", Data: u})
		return
	}
	if err := s.store.DeleteUser(r.Context(), u.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
