package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/ArnobKumarSaha/halfband/internal/scoring"
)

type User struct {
	ID           int64      `json:"-"`
	Username     string     `json:"username"`
	PasswordHash string     `json:"-"`
	RecoveryHash string     `json:"-"`
	Timezone     string     `json:"timezone"`
	ExamDate     string     `json:"examDate"`
	NewPerDay    int        `json:"newPerDay"`
	Targets      [4]float64 `json:"targets"`
}

func (u User) Now() time.Time {
	loc, err := time.LoadLocation(u.Timezone)
	if err != nil {
		loc = time.UTC
	}
	return time.Now().In(loc)
}

func (u User) Today() string { return u.Now().Format(dateLayout) }

func (u User) Target(m scoring.Module) float64 {
	for i, mod := range scoring.Modules {
		if mod == m {
			return u.Targets[i]
		}
	}
	return 0
}

func (u User) OverallTarget() float64 { return scoring.Overall(u.Targets) }

func (u User) DaysLeft() (int, bool) {
	exam, err := time.Parse(dateLayout, u.ExamDate)
	if err != nil {
		return 0, false
	}
	today, err := time.Parse(dateLayout, u.Today())
	if err != nil {
		return 0, false
	}
	return int(exam.Sub(today).Hours() / 24), true
}

const userColumns = `id, username, password_hash, recovery_hash, timezone, exam_date, new_per_day,
	target_listening, target_reading, target_writing, target_speaking`

func scanUser(row interface{ Scan(...any) error }) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.RecoveryHash, &u.Timezone, &u.ExamDate, &u.NewPerDay,
		&u.Targets[0], &u.Targets[1], &u.Targets[2], &u.Targets[3])
	return u, notFound(err)
}

func (s *Store) CreateUser(ctx context.Context, username, passwordHash, recoveryHash, timezone string) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		"INSERT INTO users (username, password_hash, recovery_hash, timezone) VALUES (?, ?, ?, ?)",
		username, passwordHash, recoveryHash, timezone)
	if err != nil {
		return 0, wrapUnique(err)
	}
	return res.LastInsertId()
}

func (s *Store) UserByName(ctx context.Context, username string) (User, error) {
	return scanUser(s.db.QueryRowContext(ctx, "SELECT "+userColumns+" FROM users WHERE username = ?", username))
}

func (s *Store) UserBySession(ctx context.Context, tokenHash string) (User, error) {
	return scanUser(s.db.QueryRowContext(ctx, "SELECT "+userColumns+` FROM users WHERE id =
		(SELECT user_id FROM sessions WHERE token_hash = ? AND expires_at > ?)`, tokenHash, time.Now().Unix()))
}

func (s *Store) CreateSession(ctx context.Context, uid int64, tokenHash string, expires time.Time) error {
	if _, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at <= ?", time.Now().Unix()); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, "INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (?, ?, ?)", tokenHash, uid, expires.Unix())
	return err
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", tokenHash)
	return err
}

func (s *Store) ResetCredentials(ctx context.Context, uid int64, passwordHash, recoveryHash string) error {
	if err := affected(s.db.ExecContext(ctx, "UPDATE users SET password_hash = ?, recovery_hash = ? WHERE id = ?",
		passwordHash, recoveryHash, uid)); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", uid)
	return err
}

func (s *Store) UpdateSettings(ctx context.Context, u User) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := affected(tx.ExecContext(ctx, `UPDATE users SET timezone = ?, exam_date = ?, new_per_day = ?,
			target_listening = ?, target_reading = ?, target_writing = ?, target_speaking = ? WHERE id = ?`,
			u.Timezone, u.ExamDate, u.NewPerDay, u.Targets[0], u.Targets[1], u.Targets[2], u.Targets[3], u.ID)); err != nil {
			return err
		}
		today := u.Today()
		if u.ExamDate <= today {
			return nil
		}
		rows, err := tx.QueryContext(ctx, "SELECT id, step FROM cards WHERE user_id = ? AND due_on >= ?", u.ID, u.ExamDate)
		late, err := collect(rows, err, func(r *sql.Rows) (Card, error) {
			var c Card
			return c, r.Scan(&c.ID, &c.Step)
		})
		if err != nil {
			return err
		}
		for _, c := range late {
			// step already points past the interval that produced this due date.
			if _, err := tx.ExecContext(ctx, "UPDATE cards SET due_on = ? WHERE id = ?", NextDue(c.ID, c.Step, today, u.ExamDate), c.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) DeleteUser(ctx context.Context, uid int64) error {
	return affected(s.db.ExecContext(ctx, "DELETE FROM users WHERE id = ?", uid))
}
