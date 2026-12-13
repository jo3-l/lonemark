# lonemark

A small local site for self-assigned, proof-based homework. Courses and
assignments are stored in a SQLite database, with problem statements in Typst. The
student downloads a Typst template, writes their answers, and uploads the `.typ`
(along with any images it uses) before the deadline. After the deadline an LLM
grades each problem, and after a delay (plus jitter) the annotated work comes back.
See `AUTHORING.md` for managing courses and assignments, and
`internal/mcpserver/authoring-guide.md` for what an assignment contains.

## Develop

Requires Go 1.27+ and Typst 0.15 (`typst` on `PATH`). The first compile needs a
network connection, for the Typst packages that `typst-common` uses.

- `just test` vets and runs the tests, which use temporary folders.
- `just dev` runs the working tree against `./dev-home`. Don't run lonemark
  against `~/.lonemark`, the default home folder: it has the user's real data.
- Set `provider = "fake"` under `[grader]` in the home folder's `lonemark.toml`
  to try grading without an LLM.
- To change the database's schema, add a file to `internal/db/migrations/`;
  never edit a released one. lonemark refuses to start on an older schema until
  `lonemark migrate` is run.

## Home folder

```
lonemark.toml       settings and default grader prompt; may hold an API key
lonemark.db         courses, assignments, submissions, grading state and
                    results (SQLite)
logs/llm.jsonl      every LLM call, for debugging
cache/              rendered HTML; safe to delete
```

Only one server can use a folder at a time. Stop it before running `regrade` or
`retry-grading`; `check` and `mcp` work while it runs.

## Layout

```
internal/
  config/        lonemark.toml, read once at startup
  db/            lonemark's data store: the entity types (model.go) and a SQLite
                 database of courses and assignments (courses_assignments.go;
                 creating, editing and deleting assignments is in
                 assignment_edit.go),
                 submissions and their answers, grading states and results.
                 Nothing else touches it.
  typst/         compiling to HTML: jobs are a source plus files (data); workdirs
                 and the cache are internal
  assignmenttypst/
                 assignments in Typst: generating the template that students
                 fill in, and cutting a filled-in copy back into answers
                 (template.go); HTML export, which swaps the template's paged
                 layout for assignment-template-html.typ, and checking that an
                 assignment compiles (html.go); saving assignments only if they
                 compile (save.go); and typst-common/, the built-in copy of
                 typst-common, less what assignments don't use
  llmgrader/     grading with an LLM: one answer (prompt, model call via the
                 official Anthropic and OpenAI SDKs, feedback validation), the
                 call log, and the background worker (bgworker.go) that grades
                 assignments at their deadlines
  web/           pages: each handler reads, derives its view with pure functions
                 (e.g. progressOf), and renders. answer_annotations.go
                 highlights the passages comments refer to. The admin pages are
                 admin*.go and templates/admin_*.html
  mcpserver/     the tools that "lonemark mcp" serves to AI agents: courses and the
                 server itself (mcpserver.go), assignments (assignments.go), and
                 the guide that agents read (authoring-guide.md)
cmd/lonemark/    serve, mcp, check, migrate, regrade, retry-grading; finding, creating
                 and locking the home folder (home.go)
```
