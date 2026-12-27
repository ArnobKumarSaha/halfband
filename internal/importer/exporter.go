package importer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ArnobKumarSaha/halfband/internal/markdown"
	"github.com/ArnobKumarSaha/halfband/internal/scoring"
	"github.com/ArnobKumarSaha/halfband/internal/store"
)

func ExportErrors(ctx context.Context, st *store.Store, u store.User, dir string) error {
	const noLimit = -1
	for _, target := range []struct {
		module scoring.Module
		header string
		row    func(store.Mistake) []string
	}{
		{scoring.Writing, "| My text | Correction | Type | Why |", func(m store.Mistake) []string {
			why := m.Why
			if m.Lesson != "" {
				why = strings.TrimSpace(why + " → " + m.Lesson)
			}
			return []string{m.Mine, m.Correct, m.Type, why}
		}},
		{scoring.Reading, "| Test | Q | Mine → Correct | Type | Trap | Rule |", func(m store.Mistake) []string {
			test, q, _ := strings.Cut(m.Source, " Q")
			return []string{strings.TrimSuffix(test, " ·"), q, m.Mine + " → " + m.Correct, m.Type, m.Why, m.Lesson}
		}},
	} {
		mistakes, err := st.Mistakes(ctx, u.ID, target.module, "", noLimit, 0)
		if err != nil {
			return err
		}
		if len(mistakes) == 0 {
			continue
		}
		slices.SortFunc(mistakes, func(a, b store.Mistake) int { return int(a.ID - b.ID) })
		lines := []string{target.header, "|" + strings.Repeat("---|", strings.Count(target.header, "|")-1)}
		for _, m := range mistakes {
			cells := target.row(m)
			for i := range cells {
				cells[i] = markdown.EscapeCell(cells[i])
			}
			lines = append(lines, "| "+strings.Join(cells, " | ")+" |")
		}
		path := filepath.Join(dir, string(target.module), "error.md")
		if err := replaceFirstTable(path, lines); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	return nil
}

func replaceFirstTable(path string, table []string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(string(raw), "\n")
	start := slices.IndexFunc(lines, markdown.IsRow)
	if start < 0 {
		return errors.New("no table to replace")
	}
	end := start
	for end < len(lines) && markdown.IsRow(lines[end]) {
		end++
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(slices.Concat(lines[:start], table, lines[end:]), "\n")), info.Mode().Perm()); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
