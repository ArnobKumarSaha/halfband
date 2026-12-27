# Halfband

A free study log for people preparing for IELTS: practice scores, repeated mistakes, vocabulary, phrases and rules in one place.

- **Practice log:** record a full test or a single part, with the questions you got wrong and their type.
- **Error log:** each mistake counts how often you repeat it.
- **Library:** words, phrases and sentence structures.
- **Rules:** official test rules with sources, tips, and rules you write yourself.
- **Review:** everything becomes a card. Reviews are spaced over 1, 3, 7, 14, 30 and 60 days, and moved ahead of your exam date.
- **Essay marking:** builds a request for an AI assistant and imports the error table from its reply. No API key is used.

## Run

Needs Go 1.27.

```sh
git clone https://github.com/ArnobKumarSaha/halfband.git
cd halfband
make run
```

Open http://127.0.0.1:8080 and create an account. Save the recovery code: it is the only way to reset a forgotten password.

Data is stored in `~/.local/share/halfband/`, with a backup at each start and every 24 hours. The last 14 are kept.

## Add your own words

In the app, open **Library → Add an entry → Paste a list**. Use one line per entry, or paste rows from a spreadsheet:

```
tackle | make a determined effort to deal with | Governments must tackle obesity.
```

## Import and export notes

These commands are for whoever runs the server. They expect the author's own folder layout, so most people should paste a list instead.

```sh
make build
./bin/halfband import -user NAME FOLDER
./bin/halfband export -user NAME FOLDER
```

`NAME` is an existing account. Set its exam date before importing.

- **import** reads the files below and prints what it skipped. Missing files are ignored, your files are not changed, and running it again adds no duplicates.
- **export** replaces the first table in `writing/error.md` and `reading/error.md` with the errors in the app. Other text in those files stays.

| File in `FOLDER` | Becomes |
|---|---|
| `writing/error.md`, `reading/error.md` | Errors |
| `writing/vocab.md`, `writing/improve.md`, `vocabulary/ted/*.md` | Words and phrases |
| `vocabulary/vocabulary-bank.xlsx`, `grammar/prepositions.xlsx` | Words and phrases |
| `grammar/article-rules.xlsx` | Rules and errors |
| `writing/structure.md`, `reading/ielts-reading-plan.md`, `listening/ielts-listening-plan.md`, `listening/liz-tips.md` | Rules, one for each `##` section |

## Host

```sh
docker build -t halfband .
docker run -p 8080:8080 -v halfband:/data -e HALFBAND_SECURE_COOKIES=true halfband
```

Put it behind a proxy that provides HTTPS. Run one instance only, because SQLite is a single file.

| Variable | Default | Use |
|---|---|---|
| `HALFBAND_ADDR` | `127.0.0.1:8080` | Listen address |
| `HALFBAND_DB` | `~/.local/share/halfband/halfband.db` | Database file |
| `HALFBAND_ALLOW_SIGNUP` | `true` | Set to `false` to close new accounts |
| `HALFBAND_SECURE_COOKIES` | `false` | Set to `true` when served over HTTPS |
| `HALFBAND_TRUST_PROXY` | `false` | Set to `true` behind one proxy that sets `X-Forwarded-For` |

## Contribute

Read [CLAUDE.md](CLAUDE.md) for the code structure and rules, and [plan.md](plan.md) for what comes next. Run `make fmt && make build && make vet` before you commit.

## Test material

Don't add passages, recordings or questions from published tests. Official rules live in `internal/web/official-rules.json`; each needs a source link and must be written in your own words.

Halfband is not affiliated with, or approved by, the IELTS Partners. IELTS is their registered trade mark.

## Licence

[MIT](LICENSE). The Archivo typeface in `internal/web/static/fonts` is under the [SIL Open Font License](internal/web/static/fonts/OFL.txt).
