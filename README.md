# lonemark

A small local site for self-assigned, proof-based homework. Assignments are
TOML + Typst files. You download a Typst template, write your answers, and
upload the `.typ` (along with any images it uses) before the deadline. After the
deadline an LLM grades each problem, and after a delay (plus jitter) the
annotated work comes back. See `AUTHORING.md` for the content format.

## Run

Requires Go 1.27+ and Typst 0.15 (`typst` on `PATH`). The first compile needs a
network connection, for the Typst packages that `typst-common` uses.

```sh
go build -o lonemark ./cmd/lonemark
./lonemark            # http://127.0.0.1:8341
```

The first run creates the home folder, `~/.lonemark`, and prints what it made:

```
~/.lonemark/
  lonemark.toml       settings; may hold an API key
  content/            courses, assignments, grader prompts (see AUTHORING.md)
  lonemark.db         submissions, grading state and results (SQLite)
  logs/llm.jsonl      every LLM call, for debugging
  cache/              rendered HTML; safe to delete
```

Use another folder with `-home dir` or `$LONEMARK_HOME`. Only one server can use
a folder at a time.

Submissions wait ungraded until you set a provider under `[grader]` in
`lonemark.toml` and restart. `provider = "fake"` tries the app without an LLM.

```sh
lonemark check                   # validate the content; works while the server runs
lonemark regrade cs341/a3        # discard a grading, to redo it (stop the server first)
lonemark retry-grading cs341/a3  # retry what grading gave up on (stop the server first)
lonemark migrate                 # upgrade the database, after a backup
```

After an upgrade that changes the database's schema, lonemark refuses to start
until you run `lonemark migrate`.

To back up, stop the server and copy the folder. While it's running, copy the
database with `sqlite3 ~/.lonemark/lonemark.db "VACUUM INTO 'backup.db'"`, since
recent changes may still be in `lonemark.db-wal`.

## Develop

`just dev` runs the working tree against `./dev-home`, so it can't touch your
real data; `just test` runs the tests, which use temporary folders. To change
the schema, add a file to `internal/db/migrations/`; never edit a released one.

## Design

- **Content is files, state is a database.** Courses and assignments are edited
  by hand or by an agent, so there's no admin UI. What lonemark records is in
  SQLite.
- **Templates have no markers.** The generated `#problem[id][...]` blocks are
  the cut points: their exact text is known, so answers are extracted by
  substring matching, without parsing Typst.
- **A page's answers compile as one document,** then are split, so that
  cross-references and counters work as in the PDF. If that fails, each compiles
  alone, so one broken answer doesn't hide the rest. Statements work the same way.
- **Highlights can't break an answer.** Only numbered marks are inserted into its
  Typst, never comment text, and marks that don't compile are dropped. Their
  comments are still shown, unanchored.
- **The score is computed from the deductions,** not returned by the model, so it
  always matches the comments.
- **The return time is drawn once,** when grading starts, and stored, so reloads
  and restarts don't move it.

## Layout

```
internal/
  config/        lonemark.toml, read once at startup
  db/            lonemark's data store: the entity types (model.go), the content
                 directory (courses, assignments, prompts; reloaded on change)
                 and a SQLite database (submissions and their answers, grading
                 states and results). Nothing else touches either.
  answerfile/    the file students download, fill in and hand in: the
                 generated template, and cutting a filled-in copy back into
                 answers. No file I/O.
  typsthtml/     compiling to HTML: jobs are a source plus files (data); workdirs
                 and the cache are internal
  typstcommon/   the built-in copy of typst-common, less what assignments don't use
  llmgrader/     grading with an LLM: one answer (prompt, model call via the
                 official Anthropic and OpenAI SDKs, feedback validation), the
                 call log, and the background worker (bgworker.go) that grades
                 assignments at their deadlines: it plans what's left to do,
                 then carries the plan out, saving each step in the database
  web/           pages: each handler reads, derives its view with pure functions
                 (e.g. progressOf), and renders; typst.go swaps the
                 template's paged layout for assignment-template-html.typ, and
                 answer_annotations.go highlights the passages comments refer to
cmd/lonemark/    serve, check, migrate, regrade, retry-grading; finding, creating
                 and locking the home folder (home.go)
```
