# lonemark

A local site for self-assigned, proof-based homework. Students fill in a Typst
template and upload it; an LLM grades it after the deadline.

## Commands

- `just test` vets and runs all tests. Tests that need `typst` are silently skipped
  if it isn't on `PATH`. The first compile downloads Typst packages.
- `just dev` serves the working tree from `./dev-home`. To grade without an LLM, set
  `provider = "fake"` under `[grader]` in `dev-home/lonemark.toml`.
- `just bench` runs `lonemark-bench`, which compares models and prompts on past answers
  in `./benchmark`, which is private and gitignored. `just bench run`, `just bench grade`
  and `just bench-all` cost money, except with `-dry-run` or a model file that has
  `provider = "fake"`.

**Never read or write `~/.lonemark`**, lonemark's default home folder: it has the
user's real data. Pass `-home ./dev-home` to every subcommand you run directly. Agent
sandboxes may block the folder; if you get a permission error there, the command is
using the wrong home folder. Fix the command and don't work around the block.

## Guidelines

- Only `internal/db` touches the database. To change the schema, add a file to
  `internal/db/migrations/`; never edit a released one.
- Keep `internal/typst` generic. Anything specific to the assignment format,
  including typst-common, usually belongs in `internal/assignmenttypst`.
- Don't edit `internal/assignmenttypst/typst-common/`: it is copied from another
  repo by `just sync-typst-common`. HTML-specific changes go in
  `assignment-template-html.typ`, which replaces its `assignment-template.typ` when
  rendering HTML.
- In `internal/web`, handlers read data, derive the view with pure functions,
  then render.
