package store

import (
	"context"
	"database/sql"
	"time"
)

type Card struct {
	ID       int64
	Type     string
	TargetID int64
	Step     int
	DueOn    string
	IsNew    bool
}

type QueueCounts struct {
	Due   int
	New   int
	Total int
}

func (q QueueCounts) Left() int { return q.Due + q.New }

var intervals = []int{1, 3, 7, 14, 30, 60}

var ReviewSteps = len(intervals)

const finalReviewDays = 7

// NextDue pulls any review that would land on or after the exam back into the last week before it,
// spread by card id so they do not all fall on the final day.
func NextDue(cardID int64, step int, today, exam string) string {
	now, err := time.Parse(dateLayout, today)
	if err != nil {
		return today
	}
	days := intervals[min(max(step, 0), len(intervals)-1)]
	if examDay, err := time.Parse(dateLayout, exam); err == nil {
		lastDay := int(examDay.Sub(now).Hours()/24) - 1
		if lastDay >= 1 && days > lastDay {
			days = lastDay - int(cardID%int64(min(finalReviewDays, lastDay)))
		}
	}
	return now.AddDate(0, 0, days).Format(dateLayout)
}

func (s *Store) Queue(ctx context.Context, u User) (QueueCounts, error) {
	var q QueueCounts
	var fresh, introduced int
	today := u.Today()
	err := s.db.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(due_on <> '' AND due_on <= ?), 0), COALESCE(SUM(due_on = ''), 0),
		COALESCE(SUM(introduced_on = ?), 0), COUNT(*) FROM cards WHERE user_id = ? AND paused = 0`,
		today, today, u.ID).Scan(&q.Due, &fresh, &introduced, &q.Total)
	q.New = min(fresh, max(0, u.NewPerDay-introduced))
	return q, err
}

// ReviewedToday leaves out cards marked forgotten, because those are still in today's queue.
func (s *Store) ReviewedToday(ctx context.Context, u User) (int, error) {
	now := u.Now()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM cards WHERE user_id = ? AND paused = 0 AND reviewed_at >= ? AND due_on > ?`,
		u.ID, midnight.UnixNano(), u.Today()).Scan(&n)
	return n, err
}

func scanCard(row *sql.Row) (Card, error) {
	var c Card
	err := row.Scan(&c.ID, &c.Type, &c.TargetID, &c.Step, &c.DueOn)
	c.IsNew = c.DueOn == ""
	return c, notFound(err)
}

func (s *Store) NextCard(ctx context.Context, u User, q QueueCounts) (Card, error) {
	const columns = "SELECT id, target_type, target_id, step, due_on FROM cards "
	if q.Due > 0 {
		return scanCard(s.db.QueryRowContext(ctx, columns+`WHERE user_id = ? AND paused = 0 AND due_on <> '' AND due_on <= ?
			ORDER BY reviewed_at, id LIMIT 1`, u.ID, u.Today()))
	}
	if q.New > 0 {
		return scanCard(s.db.QueryRowContext(ctx, columns+`WHERE user_id = ? AND paused = 0 AND due_on = ''
			ORDER BY CASE target_type WHEN 'error' THEN 0 WHEN 'item' THEN 1 ELSE 2 END, id LIMIT 1`, u.ID))
	}
	return Card{}, ErrNotFound
}

func (s *Store) Grade(ctx context.Context, u User, cardID int64, remembered bool) error {
	today := u.Today()
	return s.tx(ctx, func(tx *sql.Tx) error {
		var step int
		if err := tx.QueryRowContext(ctx, "SELECT step FROM cards WHERE id = ? AND user_id = ?", cardID, u.ID).Scan(&step); err != nil {
			return notFound(err)
		}
		due := today
		if remembered {
			due = NextDue(cardID, step, today, u.ExamDate)
			step = min(step+1, len(intervals)-1)
		} else {
			step = 0
		}
		return affected(tx.ExecContext(ctx, `UPDATE cards SET step = ?, due_on = ?, reviewed_at = ?,
			introduced_on = CASE introduced_on WHEN '' THEN ? ELSE introduced_on END WHERE id = ? AND user_id = ?`,
			step, due, time.Now().UnixNano(), today, cardID, u.ID))
	})
}

func (s *Store) PauseCard(ctx context.Context, uid, cardID int64) error {
	return affected(s.db.ExecContext(ctx, "UPDATE cards SET paused = 1 WHERE id = ? AND user_id = ?", cardID, uid))
}

func (s *Store) ResumeCard(ctx context.Context, uid int64, target string, id int64) error {
	return affected(s.db.ExecContext(ctx, "UPDATE cards SET paused = 0 WHERE target_type = ? AND target_id = ? AND user_id = ?", target, id, uid))
}

func (s *Store) CardPaused(ctx context.Context, uid int64, target string, id int64) (bool, error) {
	var paused bool
	err := s.db.QueryRowContext(ctx, "SELECT paused FROM cards WHERE target_type = ? AND target_id = ? AND user_id = ?", target, id, uid).Scan(&paused)
	return paused, notFound(err)
}

func (s *Store) SetProgress(ctx context.Context, uid int64, target string, id int64, step int, due string) error {
	return affected(s.db.ExecContext(ctx, `UPDATE cards SET step = ?, due_on = ?, introduced_on = 'imported'
		WHERE target_type = ? AND target_id = ? AND user_id = ?`, step, due, target, id, uid))
}
