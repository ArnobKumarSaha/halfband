package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/xuri/excelize/v2"

	"github.com/ArnobKumarSaha/halfband/internal/markdown"
	"github.com/ArnobKumarSaha/halfband/internal/scoring"
	"github.com/ArnobKumarSaha/halfband/internal/store"
)

type Importer struct {
	Store *store.Store
	User  store.User
	Out   io.Writer
	Now   string

	source         string
	added, skipped int
}

type fileImport struct {
	path string
	run  func(context.Context, string) error
}

func (im *Importer) Run(ctx context.Context, dir string) error {
	files := []fileImport{
		{"writing/error.md", im.writingErrors},
		{"reading/error.md", im.readingErrors},
		{"grammar/article-rules.xlsx", im.articleRules},
		{"grammar/prepositions.xlsx", im.prepositions},
		{"writing/vocab.md", im.wordTables},
		{"writing/improve.md", im.upgrades},
		{"vocabulary/vocabulary-bank.xlsx", im.vocabularyBank},
		{"writing/structure.md", im.sections(scoring.Writing)},
		{"reading/ielts-reading-plan.md", im.sections(scoring.Reading)},
		{"listening/ielts-listening-plan.md", im.sections(scoring.Listening)},
		{"listening/liz-tips.md", im.sections(scoring.Listening)},
	}
	talks, err := filepath.Glob(filepath.Join(dir, "vocabulary/ted/*.md"))
	if err != nil {
		return err
	}
	for _, talk := range talks {
		files = append(files, fileImport{"vocabulary/ted/" + filepath.Base(talk), im.wordTables})
	}
	for _, f := range files {
		im.source, im.added, im.skipped = f.path, 0, 0
		if err := f.run(ctx, filepath.Join(dir, f.path)); errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(im.Out, "%s: not found\n", f.path)
			continue
		} else if err != nil {
			return fmt.Errorf("%s: %w", f.path, err)
		}
		fmt.Fprintf(im.Out, "%s: %d added, %d skipped\n", f.path, im.added, im.skipped)
	}
	return nil
}

func (im *Importer) result(label string, err error) error {
	if errors.Is(err, store.ErrDuplicate) {
		im.skip(label, "already there")
		return nil
	}
	if err == nil {
		im.added++
	}
	return err
}

func (im *Importer) skip(label, reason string) {
	im.skipped++
	fmt.Fprintf(im.Out, "  skipped %q: %s\n", label, reason)
}

func (im *Importer) item(ctx context.Context, i store.Item, status string) error {
	if i.Text == "" {
		im.skip(i.Example, "no text")
		return nil
	}
	if i.Kind == "" {
		i.Kind = "vocab"
		if strings.ContainsAny(i.Text, " +") {
			i.Kind = "phrase"
		}
	}
	id, err := im.Store.SaveItem(ctx, im.User.ID, i)
	if err := im.result(i.Text, err); err != nil || id == 0 {
		return err
	}
	switch status {
	case "Learning":
		return im.Store.SetProgress(ctx, im.User.ID, "item", id, 1, im.Now)
	case "Known":
		const knownStep = 3
		return im.Store.SetProgress(ctx, im.User.ID, "item", id, knownStep, store.NextDue(id, knownStep, im.Now, im.User.ExamDate))
	}
	return nil
}

func (im *Importer) mistake(ctx context.Context, m store.Mistake) error {
	if m.Mine == "" || m.Correct == "" {
		im.skip(m.Mine+m.Correct, "needs both the error and the correction")
		return nil
	}
	m.LastSeen = im.Now
	_, err := im.Store.FindMistake(ctx, im.User.ID, m)
	if err == nil {
		return im.result(m.Mine, store.ErrDuplicate)
	}
	if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	_, err = im.Store.SaveMistake(ctx, im.User.ID, m)
	return im.result(m.Mine, err)
}

func (im *Importer) rule(ctx context.Context, r store.Rule) error {
	_, err := im.Store.SaveRule(ctx, im.User.ID, r)
	return im.result(r.Title, err)
}

func (im *Importer) writingErrors(ctx context.Context, path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	for _, t := range markdown.Tables(string(raw)) {
		for _, row := range t.Rows {
			if err := im.mistake(ctx, store.Mistake{Module: scoring.Writing, Mine: markdown.Cell(row, t.Column("my text")),
				Correct: markdown.Cell(row, t.Column("correction")), Type: markdown.Cell(row, t.Column("type")), Why: markdown.Cell(row, t.Column("why"))}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (im *Importer) readingErrors(ctx context.Context, path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	for _, t := range markdown.Tables(string(raw)) {
		for _, row := range t.Rows {
			mine, correct, _ := strings.Cut(markdown.Cell(row, t.Column("mine → correct")), "→")
			if err := im.mistake(ctx, store.Mistake{Module: scoring.Reading, Mine: strings.TrimSpace(mine), Correct: strings.TrimSpace(correct),
				Source: markdown.Cell(row, t.Column("test")) + " Q" + markdown.Cell(row, t.Column("q")),
				Type:   markdown.Cell(row, t.Column("type")), Why: markdown.Cell(row, t.Column("trap")), Lesson: markdown.Cell(row, t.Column("rule"))}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (im *Importer) wordTables(ctx context.Context, path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	for _, t := range markdown.Tables(string(raw)) {
		word := t.Column("word", "word / phrase")
		if word < 0 {
			for _, row := range t.Rows {
				im.skip(strings.Join(row, " | "), "not a word table")
			}
			continue
		}
		topic := t.Heading
		if name := strings.TrimSuffix(filepath.Base(path), ".md"); name != "vocab" {
			topic = "TED: " + strings.ReplaceAll(name, "_", " ")
		}
		for _, row := range t.Rows {
			dash := func(names ...string) string { return strings.Trim(markdown.Cell(row, t.Column(names...)), "–- ") }
			if err := im.item(ctx, store.Item{Text: strings.ReplaceAll(markdown.Cell(row, word), "**", ""), Meaning: markdown.Cell(row, t.Column("meaning")),
				Example: markdown.Cell(row, t.Column("example", "sentence")), Synonyms: dash("synonym"), Antonyms: dash("antonym"),
				Note: markdown.Cell(row, t.Column("side note")), Topic: topic}, ""); err != nil {
				return err
			}
		}
	}
	return nil
}

var upgradeRe = regexp.MustCompile(`^- (.+?) → (.+)$`)

func (im *Importer) upgrades(ctx context.Context, path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	topic := ""
	for _, line := range strings.Split(string(raw), "\n") {
		if h, ok := strings.CutPrefix(line, "**"); ok {
			topic = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(h), "**"))
			continue
		}
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		m := upgradeRe.FindStringSubmatch(line)
		if m == nil {
			if text := strings.Trim(line, "-* "); strings.HasPrefix(line, "- *") {
				if err := im.item(ctx, store.Item{Kind: "structure", Text: text, Topic: topic}, ""); err != nil {
					return err
				}
				continue
			}
			im.skip(line, "no replacement given")
			continue
		}
		if err := im.item(ctx, store.Item{Kind: "phrase", Text: strings.Trim(m[2], "* "), Meaning: "Better than: " + m[1], Topic: topic}, ""); err != nil {
			return err
		}
	}
	return nil
}

func (im *Importer) sections(module scoring.Module) func(context.Context, string) error {
	return func(ctx context.Context, path string) error {
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, s := range markdown.Sections(string(raw)) {
			if s.Body == "" {
				im.skip(s.Heading, "empty section")
				continue
			}
			if err := im.rule(ctx, store.Rule{Kind: "tip", Module: module, Title: s.Heading, Body: s.Body}); err != nil {
				return err
			}
		}
		return nil
	}
}

func readSheets(path string, use func(func(sheet string) ([][]string, error)) error) (err error) {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	book, err := excelize.OpenFile(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, book.Close()) }()
	return use(func(sheet string) ([][]string, error) { return book.GetRows(sheet) })
}

// tableRows returns the rows under the first row whose cells include every wanted header.
func tableRows(rows [][]string, headers ...string) ([]map[string]string, error) {
	for i, row := range rows {
		index := map[string]int{}
		for c, name := range row {
			index[strings.TrimSpace(name)] = c
		}
		found := true
		for _, h := range headers {
			if _, ok := index[h]; !ok {
				found = false
			}
		}
		if !found {
			continue
		}
		var out []map[string]string
		for _, r := range rows[i+1:] {
			rec, filled := map[string]string{}, false
			for name, c := range index {
				rec[name] = strings.TrimSpace(markdown.Cell(r, c))
				filled = filled || rec[name] != ""
			}
			if filled {
				out = append(out, rec)
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("no table with the columns %s", strings.Join(headers, ", "))
}

func (im *Importer) vocabularyBank(ctx context.Context, path string) error {
	return readSheets(path, func(sheet func(string) ([][]string, error)) error {
		for _, s := range []struct {
			name, word string
			build      func(map[string]string) store.Item
		}{
			{"Vocabulary", "Word", func(r map[string]string) store.Item {
				return store.Item{Text: r["Word"], Synonyms: r["Synonyms"], Antonyms: r["Antonyms"], Collocations: r["Common collocations"],
					Example: r["Example sentence"], Note: r["Notes"], Topic: r["Group"]}
			}},
			{"Basic words", "Word", func(r map[string]string) store.Item {
				return store.Item{Text: r["Word"], Synonyms: r["Synonyms / Related words"], Topic: r["Group"]}
			}},
			{"Sheet1", "Word", func(r map[string]string) store.Item {
				return store.Item{Text: r["Word"], Meaning: r["Meaning"], Example: r["Sentence"]}
			}},
		} {
			raw, err := sheet(s.name)
			if err != nil {
				return err
			}
			rows, err := tableRows(raw, s.word)
			if err != nil {
				return fmt.Errorf("sheet %s: %w", s.name, err)
			}
			for _, r := range rows {
				if err := im.item(ctx, s.build(r), r["Status"]); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (im *Importer) prepositions(ctx context.Context, path string) error {
	return readSheets(path, func(sheet func(string) ([][]string, error)) error {
		raw, err := sheet("Collocations")
		if err != nil {
			return err
		}
		rows, err := tableRows(raw, "Correct chunk", "Wrong version")
		if err != nil {
			return err
		}
		for _, r := range rows {
			if err := im.item(ctx, store.Item{Kind: "phrase", Text: r["Correct chunk"], Meaning: r["Bengali meaning"], Example: r["Example sentence"],
				Note: "Not: " + r["Wrong version"], Topic: "Prepositions"}, ""); err != nil {
				return err
			}
		}
		if raw, err = sheet("No Preposition"); err != nil {
			return err
		}
		if rows, err = tableRows(raw, "Correct", "Wrong", "Example"); err != nil {
			return err
		}
		for _, r := range rows {
			if err := im.item(ctx, store.Item{Kind: "phrase", Text: r["Correct"], Example: r["Example"],
				Note: strings.TrimSpace("Not: " + r["Wrong"] + ". " + r["Note"]), Topic: "Verbs without a preposition"}, ""); err != nil {
				return err
			}
		}
		return nil
	})
}

func (im *Importer) articleRules(ctx context.Context, path string) error {
	return readSheets(path, func(sheet func(string) ([][]string, error)) error {
		raw, err := sheet("1_Core_Rules")
		if err != nil {
			return err
		}
		rows, err := tableRows(raw, "Rule", "Correct", "Wrong")
		if err != nil {
			return err
		}
		for _, r := range rows {
			if r["Rule"] == "" {
				continue
			}
			if err := im.rule(ctx, store.Rule{Kind: "tip", Module: scoring.Writing, Title: r["Rule"],
				Body: "**Correct:** " + r["Correct"] + "\n\n**Wrong:** " + r["Wrong"]}); err != nil {
				return err
			}
		}
		if raw, err = sheet("5_Your_Errors"); err != nil {
			return err
		}
		if rows, err = tableRows(raw, "You wrote", "Rule broken", "Correction"); err != nil {
			return err
		}
		for _, r := range rows {
			if err := im.mistake(ctx, store.Mistake{Module: scoring.Writing, Type: "article", Mine: r["You wrote"], Correct: r["Correction"],
				Why: r["Rule broken"], Lesson: r["Pattern to internalise"], Source: "Sea paragraph"}); err != nil {
				return err
			}
		}
		return nil
	})
}
