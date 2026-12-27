# Halfband

Free, open-source study log for IELTS students. Live data is per account; there is no shared content except the official rules.

## Goals
- One place for practice scores, repeated errors, vocabulary, phrases, sentence structures and rules.
- Show what holds a student's band back, and bring it back for review before the exam date.
- Work well on phone and laptop. No email, adverts or tracking.

## Stack
- Go 1.27, standard library `net/http` and `html/template`. No web framework.
- SQLite through `modernc.org/sqlite` (no cgo). One running instance only.
- Plain CSS and JavaScript, embedded in the binary. No Node, no build step.
- `excelize` is used only by the importer. Ask before adding a dependency.

## Structure
- `main.go`: commands (`serve`, `import`, `export`), environment settings, daily backup.
- `internal/store`: schema, migrations and all SQL. `cards.go` holds the review schedule.
- `internal/scoring`: band estimates and rounding, with source links.
- `internal/web`: `server.go` (routes, headers), `handlers.go`, `auth.go`, `chart.go` (chart and ruler data), `icons.go`, `landing.go` (example data).
- `internal/web/templates`: one file per page, plus `layout.html` and `parts.html`.
- `internal/web/static`: CSS, JS, icons, fonts.
- `internal/web/official-rules.json`: official test rules.
- `internal/markdown`: tables and safe rendering of user text.
- `internal/importer`: the owner's personal notes only. Not a student feature.

## Rules
- Every query on user data must filter by `user_id`.
- Change the schema by appending to `migrations` in `store.go`. Never edit an entry that has shipped.
- The CSP allows only self-hosted files: no inline styles, inline scripts or CDNs.
- Forms must work without JavaScript.
- Never turn user text into `template.HTML`, except through `markdown.Render`, which escapes it first.
- Listening and Reading bands are estimates, shown only for full 40-question tests. ielts.org publishes whole bands only.
- Official rules need a source link and your own wording. Never add Cambridge passages, audio or questions.
- Keep the "not affiliated with the IELTS Partners" footer.
- Never commit databases or personal notes.

## Commands
- `make run`: build and start on http://127.0.0.1:8080
- `make fmt && make build && make vet`: run before each commit
- Use another database while testing: `HALFBAND_DB=/tmp/test.db HALFBAND_ADDR=127.0.0.1:8090 make run`
