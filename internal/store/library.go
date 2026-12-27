package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/ArnobKumarSaha/halfband/internal/scoring"
)

type Item struct {
	ID           int64  `json:"id"`
	Kind         string `json:"kind"`
	Text         string `json:"text"`
	Meaning      string `json:"meaning"`
	Example      string `json:"example"`
	Synonyms     string `json:"synonyms"`
	Antonyms     string `json:"antonyms"`
	Collocations string `json:"collocations"`
	Note         string `json:"note"`
	Topic        string `json:"topic"`
}

type Mistake struct {
	ID        int64          `json:"id"`
	Module    scoring.Module `json:"module"`
	Mine      string         `json:"mine"`
	Correct   string         `json:"correct"`
	Type      string         `json:"type"`
	Why       string         `json:"why"`
	Lesson    string         `json:"lesson"`
	Source    string         `json:"source"`
	Repeats   int            `json:"repeats"`
	LastSeen  string         `json:"lastSeen"`
	AttemptID int64          `json:"attemptId"`
	RuleID    int64          `json:"ruleId"`
	RuleTitle string         `json:"-"`
}

type Rule struct {
	ID        int64          `json:"id"`
	Kind      string         `json:"kind"`
	Module    scoring.Module `json:"module"`
	Title     string         `json:"title"`
	Body      string         `json:"body"`
	SourceURL string         `json:"sourceUrl"`
}

const itemColumns = "id, kind, text, meaning, example, synonyms, antonyms, collocations, note, topic"

func scanItem(row interface{ Scan(...any) error }) (Item, error) {
	var i Item
	err := row.Scan(&i.ID, &i.Kind, &i.Text, &i.Meaning, &i.Example, &i.Synonyms, &i.Antonyms, &i.Collocations, &i.Note, &i.Topic)
	return i, notFound(err)
}

func (s *Store) SaveItem(ctx context.Context, uid int64, i Item) (int64, error) {
	args := []any{i.Kind, i.Text, i.Meaning, i.Example, i.Synonyms, i.Antonyms, i.Collocations, i.Note, i.Topic}
	if i.ID != 0 {
		return i.ID, affected(s.db.ExecContext(ctx, `UPDATE items SET kind = ?, text = ?, meaning = ?, example = ?, synonyms = ?,
			antonyms = ?, collocations = ?, note = ?, topic = ? WHERE id = ? AND user_id = ?`, append(args, i.ID, uid)...))
	}
	return s.insertWithCard(ctx, uid, "item", `INSERT INTO items (kind, text, meaning, example, synonyms, antonyms,
		collocations, note, topic, user_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, append(args, uid)...)
}

func (s *Store) insertWithCard(ctx context.Context, uid int64, target, query string, args ...any) (int64, error) {
	var id int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return wrapUnique(err)
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO cards (user_id, target_type, target_id) VALUES (?, ?, ?)", uid, target, id)
		return err
	})
	return id, err
}

func (s *Store) Item(ctx context.Context, uid, id int64) (Item, error) {
	return scanItem(s.db.QueryRowContext(ctx, "SELECT "+itemColumns+" FROM items WHERE id = ? AND user_id = ?", id, uid))
}

func (s *Store) Items(ctx context.Context, uid int64, kind, topic, q string, limit, offset int) ([]Item, error) {
	p := likePattern(q)
	rows, err := s.db.QueryContext(ctx, "SELECT "+itemColumns+` FROM items WHERE user_id = ? AND (? = '' OR kind = ?)
		AND (? = '' OR topic = ?) AND (? = '' OR text LIKE ? ESCAPE '\' OR meaning LIKE ? ESCAPE '\' OR synonyms LIKE ? ESCAPE '\'
		OR collocations LIKE ? ESCAPE '\' OR note LIKE ? ESCAPE '\') ORDER BY id DESC LIMIT ? OFFSET ?`,
		uid, kind, kind, topic, topic, q, p, p, p, p, p, limit, offset)
	return collect(rows, err, func(r *sql.Rows) (Item, error) { return scanItem(r) })
}

func (s *Store) Topics(ctx context.Context, uid int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT DISTINCT topic FROM items WHERE user_id = ? AND topic <> '' ORDER BY topic", uid)
	return collect(rows, err, scanString)
}

func scanString(r *sql.Rows) (string, error) {
	var v string
	return v, r.Scan(&v)
}

func (s *Store) DeleteItem(ctx context.Context, uid, id int64) error {
	return affected(s.db.ExecContext(ctx, "DELETE FROM items WHERE id = ? AND user_id = ?", id, uid))
}

const mistakeSelect = `SELECT e.id, e.module, e.mine, e.correct, e.type, e.why, e.lesson, e.source, e.repeats, e.last_seen,
	COALESCE(e.attempt_id, 0), COALESCE(e.rule_id, 0), COALESCE(r.title, '') FROM errors e LEFT JOIN rules r ON r.id = e.rule_id `

func scanMistake(row interface{ Scan(...any) error }) (Mistake, error) {
	var m Mistake
	err := row.Scan(&m.ID, &m.Module, &m.Mine, &m.Correct, &m.Type, &m.Why, &m.Lesson, &m.Source, &m.Repeats, &m.LastSeen,
		&m.AttemptID, &m.RuleID, &m.RuleTitle)
	return m, notFound(err)
}

// Linked ids are resolved through the owner, so a forged id from another account is stored as NULL.
func (s *Store) SaveMistake(ctx context.Context, uid int64, m Mistake) (int64, error) {
	args := []any{m.Module, m.Mine, m.Correct, m.Type, m.Why, m.Lesson, m.Source, m.LastSeen, m.AttemptID, uid, m.RuleID, uid}
	if m.ID != 0 {
		return m.ID, affected(s.db.ExecContext(ctx, `UPDATE errors SET module = ?, mine = ?, correct = ?, type = ?, why = ?, lesson = ?,
			source = ?, last_seen = ?, attempt_id = (SELECT id FROM attempts WHERE id = ? AND user_id = ?),
			rule_id = (SELECT id FROM rules WHERE id = ? AND user_id = ?) WHERE id = ? AND user_id = ?`, append(args, m.ID, uid)...))
	}
	return s.insertWithCard(ctx, uid, "error", `INSERT INTO errors (module, mine, correct, type, why, lesson, source, last_seen,
		attempt_id, rule_id, user_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, (SELECT id FROM attempts WHERE id = ? AND user_id = ?),
		(SELECT id FROM rules WHERE id = ? AND user_id = ?), ?)`, append(args, uid)...)
}

func (s *Store) FindMistake(ctx context.Context, uid int64, m Mistake) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM errors WHERE user_id = ? AND module = ? AND mine = ? COLLATE NOCASE
		AND correct = ? COLLATE NOCASE AND source = ?`, uid, m.Module, m.Mine, m.Correct, m.Source).Scan(&id)
	return id, notFound(err)
}

func (s *Store) RepeatMistake(ctx context.Context, uid, id int64, today string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := affected(tx.ExecContext(ctx, "UPDATE errors SET repeats = repeats + 1, last_seen = ? WHERE id = ? AND user_id = ?",
			today, id, uid)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE cards SET step = 0, due_on = ?, paused = 0,
			introduced_on = CASE introduced_on WHEN '' THEN ? ELSE introduced_on END
			WHERE target_type = 'error' AND target_id = ? AND user_id = ?`, today, today, id, uid)
		return err
	})
}

func (s *Store) Mistake(ctx context.Context, uid, id int64) (Mistake, error) {
	return scanMistake(s.db.QueryRowContext(ctx, mistakeSelect+"WHERE e.id = ? AND e.user_id = ?", id, uid))
}

func (s *Store) Mistakes(ctx context.Context, uid int64, module scoring.Module, q string, limit, offset int) ([]Mistake, error) {
	p := likePattern(q)
	rows, err := s.db.QueryContext(ctx, mistakeSelect+`WHERE e.user_id = ? AND (? = '' OR e.module = ?)
		AND (? = '' OR e.mine LIKE ? ESCAPE '\' OR e.correct LIKE ? ESCAPE '\' OR e.type LIKE ? ESCAPE '\' OR e.why LIKE ? ESCAPE '\')
		ORDER BY e.repeats DESC, e.last_seen DESC, e.id DESC LIMIT ? OFFSET ?`, uid, module, module, q, p, p, p, p, limit, offset)
	return collect(rows, err, func(r *sql.Rows) (Mistake, error) { return scanMistake(r) })
}

func (s *Store) MistakesFor(ctx context.Context, uid, attemptID, ruleID int64) ([]Mistake, error) {
	rows, err := s.db.QueryContext(ctx, mistakeSelect+`WHERE e.user_id = ? AND (? = 0 OR e.attempt_id = ?) AND (? = 0 OR e.rule_id = ?)
		ORDER BY e.id`, uid, attemptID, attemptID, ruleID, ruleID)
	return collect(rows, err, func(r *sql.Rows) (Mistake, error) { return scanMistake(r) })
}

func (s *Store) DeleteMistake(ctx context.Context, uid, id int64) error {
	return affected(s.db.ExecContext(ctx, "DELETE FROM errors WHERE id = ? AND user_id = ?", id, uid))
}

const ruleColumns = "id, kind, module, title, body, source_url"

func scanRule(row interface{ Scan(...any) error }) (Rule, error) {
	var r Rule
	err := row.Scan(&r.ID, &r.Kind, &r.Module, &r.Title, &r.Body, &r.SourceURL)
	return r, notFound(err)
}

func (s *Store) SaveRule(ctx context.Context, uid int64, r Rule) (int64, error) {
	args := []any{r.Kind, r.Module, r.Title, r.Body, r.SourceURL}
	if r.ID != 0 {
		return r.ID, affected(s.db.ExecContext(ctx, `UPDATE rules SET kind = ?, module = ?, title = ?, body = ?, source_url = ?
			WHERE id = ? AND user_id = ?`, append(args, r.ID, uid)...))
	}
	return s.insertWithCard(ctx, uid, "rule", "INSERT INTO rules (kind, module, title, body, source_url, user_id) VALUES (?, ?, ?, ?, ?, ?)",
		append(args, uid)...)
}

func (s *Store) Rule(ctx context.Context, uid, id int64) (Rule, error) {
	return scanRule(s.db.QueryRowContext(ctx, "SELECT "+ruleColumns+" FROM rules WHERE id = ? AND user_id = ?", id, uid))
}

func (s *Store) Rules(ctx context.Context, uid int64, module scoring.Module) ([]Rule, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+ruleColumns+` FROM rules WHERE user_id = ? AND (? = '' OR module = ?)
		ORDER BY CASE kind WHEN 'mine' THEN 0 WHEN 'tip' THEN 1 ELSE 2 END, module, id`, uid, module, module)
	return collect(rows, err, func(r *sql.Rows) (Rule, error) { return scanRule(r) })
}

func (s *Store) DeleteRule(ctx context.Context, uid, id int64) error {
	return affected(s.db.ExecContext(ctx, "DELETE FROM rules WHERE id = ? AND user_id = ?", id, uid))
}

type Export struct {
	User     User      `json:"user"`
	Attempts []Attempt `json:"attempts"`
	Mistakes []Mistake `json:"errors"`
	Items    []Item    `json:"items"`
	Rules    []Rule    `json:"rules"`
}

func (s *Store) Export(ctx context.Context, u User) (Export, error) {
	const noLimit = -1
	attempts, err1 := s.Attempts(ctx, u.ID, "", noLimit, 0)
	for i := range attempts {
		full, err := s.Attempt(ctx, u.ID, attempts[i].ID)
		if err != nil {
			return Export{}, err
		}
		attempts[i] = full
	}
	mistakes, err2 := s.Mistakes(ctx, u.ID, "", "", noLimit, 0)
	items, err3 := s.Items(ctx, u.ID, "", "", "", noLimit, 0)
	rules, err4 := s.Rules(ctx, u.ID, "")
	return Export{u, attempts, mistakes, items, rules}, errors.Join(err1, err2, err3, err4)
}
