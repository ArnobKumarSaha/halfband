package store

import (
	"context"
	"database/sql"
	"strings"

	"github.com/ArnobKumarSaha/halfband/internal/scoring"
)

type WrongAnswer struct {
	Question int    `json:"question"`
	Type     string `json:"type"`
}

type Attempt struct {
	ID       int64          `json:"id"`
	Module   scoring.Module `json:"module"`
	Source   string         `json:"source"`
	Test     string         `json:"test"`
	Part     string         `json:"part"`
	TakenOn  string         `json:"takenOn"`
	Correct  int            `json:"correct"`
	Total    int            `json:"total"`
	Minutes  int            `json:"minutes"`
	Band     float64        `json:"band"`
	Criteria [4]float64     `json:"criteria"`
	Notes    string         `json:"notes"`
	Wrong    []WrongAnswer  `json:"wrong"`
}

func (a Attempt) Label() string {
	parts := []string{a.Source}
	if a.Test != "" {
		parts = append(parts, "Test "+a.Test)
	}
	if a.Part != "" {
		parts = append(parts, a.Part)
	}
	return strings.Join(parts, " · ")
}

func (a Attempt) Percent() float64 {
	if a.Total == 0 {
		return 0
	}
	return 100 * float64(a.Correct) / float64(a.Total)
}

func (a Attempt) Estimate() string { return scoring.EstimateBand(a.Module, a.Correct, a.Total) }

func (a Attempt) BandValue() float64 {
	if a.Band > 0 {
		return a.Band
	}
	return scoring.CriteriaBand(a.Criteria)
}

const attemptColumns = "id, module, source, test, part, taken_on, correct, total, minutes, band, c1, c2, c3, c4, notes"

func scanAttempt(row interface{ Scan(...any) error }) (Attempt, error) {
	var a Attempt
	err := row.Scan(&a.ID, &a.Module, &a.Source, &a.Test, &a.Part, &a.TakenOn, &a.Correct, &a.Total, &a.Minutes, &a.Band,
		&a.Criteria[0], &a.Criteria[1], &a.Criteria[2], &a.Criteria[3], &a.Notes)
	return a, notFound(err)
}

func (s *Store) SaveAttempt(ctx context.Context, uid int64, a Attempt) (int64, error) {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		args := []any{a.Module, a.Source, a.Test, a.Part, a.TakenOn, a.Correct, a.Total, a.Minutes, a.Band,
			a.Criteria[0], a.Criteria[1], a.Criteria[2], a.Criteria[3], a.Notes}
		if a.ID == 0 {
			res, err := tx.ExecContext(ctx, `INSERT INTO attempts (module, source, test, part, taken_on, correct, total,
				minutes, band, c1, c2, c3, c4, notes, user_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, append(args, uid)...)
			if err != nil {
				return err
			}
			if a.ID, err = res.LastInsertId(); err != nil {
				return err
			}
		} else if err := affected(tx.ExecContext(ctx, `UPDATE attempts SET module = ?, source = ?, test = ?, part = ?, taken_on = ?,
			correct = ?, total = ?, minutes = ?, band = ?, c1 = ?, c2 = ?, c3 = ?, c4 = ?, notes = ?
			WHERE id = ? AND user_id = ?`, append(args, a.ID, uid)...)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM attempt_wrong WHERE attempt_id = ?", a.ID); err != nil {
			return err
		}
		for _, w := range a.Wrong {
			if _, err := tx.ExecContext(ctx, "INSERT INTO attempt_wrong (attempt_id, question_no, question_type) VALUES (?, ?, ?)",
				a.ID, w.Question, w.Type); err != nil {
				return wrapUnique(err)
			}
		}
		return nil
	})
	return a.ID, err
}

func (s *Store) Attempt(ctx context.Context, uid, id int64) (Attempt, error) {
	a, err := scanAttempt(s.db.QueryRowContext(ctx, "SELECT "+attemptColumns+" FROM attempts WHERE id = ? AND user_id = ?", id, uid))
	if err != nil {
		return a, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT question_no, question_type FROM attempt_wrong WHERE attempt_id = ? ORDER BY question_no", id)
	a.Wrong, err = collect(rows, err, func(r *sql.Rows) (WrongAnswer, error) {
		var w WrongAnswer
		return w, r.Scan(&w.Question, &w.Type)
	})
	return a, err
}

func (s *Store) Attempts(ctx context.Context, uid int64, module scoring.Module, limit, offset int) ([]Attempt, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+attemptColumns+` FROM attempts
		WHERE user_id = ? AND (? = '' OR module = ?) ORDER BY taken_on DESC, id DESC LIMIT ? OFFSET ?`, uid, module, module, limit, offset)
	return collect(rows, err, func(r *sql.Rows) (Attempt, error) { return scanAttempt(r) })
}

func (s *Store) DeleteAttempt(ctx context.Context, uid, id int64) error {
	return affected(s.db.ExecContext(ctx, "DELETE FROM attempts WHERE id = ? AND user_id = ?", id, uid))
}

type TypeCount struct {
	Module scoring.Module
	Type   string
	Count  int
}

func (s *Store) WeakTypes(ctx context.Context, uid int64, since string, limit int) ([]TypeCount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT a.module, w.question_type, COUNT(*) AS n FROM attempt_wrong w
		JOIN attempts a ON a.id = w.attempt_id WHERE a.user_id = ? AND a.taken_on >= ?
		GROUP BY a.module, w.question_type ORDER BY n DESC, w.question_type LIMIT ?`, uid, since, limit)
	return collect(rows, err, func(r *sql.Rows) (TypeCount, error) {
		var t TypeCount
		return t, r.Scan(&t.Module, &t.Type, &t.Count)
	})
}
