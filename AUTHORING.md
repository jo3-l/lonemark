# Managing courses and assignments

Courses and assignments are stored in lonemark's database, `lonemark.db`. Manage them
on the site's admin pages, at `/admin`, or have an AI agent create and edit them with
the tools that `lonemark mcp` serves. Whole courses and assignments can only be
deleted on the admin pages. What courses and assignments contain and how to write them is in
[`internal/mcpserver/authoring-guide.md`](internal/mcpserver/authoring-guide.md),
which the tools also give to agents.

The database is in the home folder: `~/.lonemark/`, unless `$LONEMARK_HOME` or
`-home` says otherwise. `lonemark check` compiles every assignment in it.

## Connecting an agent

The admin page "Connect an agent" has these instructions ready to copy.

Run `lonemark` once first, to set up the home folder. The site doesn't have to be
running while an agent works. These commands need `lonemark` on your `PATH`. If you
run it with `-home`, add the same option, with the folder's full path, after `mcp`.

**Claude Code**

```sh
claude mcp add --scope user lonemark -- lonemark mcp
```

**Codex** (the CLI, the IDE extension and the ChatGPT desktop app share this)

```sh
codex mcp add lonemark --env PATH="$PATH" -- "$(which lonemark)" mcp
```

**Claude Desktop:** add this to `claude_desktop_config.json` (Settings → Developer →
Edit Config), then restart the app:

```json
{
  "mcpServers": {
    "lonemark": {
      "command": "/path/to/lonemark",
      "args": ["mcp"],
      "env": { "PATH": "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin" }
    }
  }
}
```

Desktop apps don't get your shell's `PATH`, so they need the full path of `lonemark`
(the output of `which lonemark`) and a `PATH` with the folder that `typst` is in. The
Codex command fills in both.

## `lonemark.toml`

lonemark's settings, in the home folder. Every setting is optional. It is read once, at startup;
restart the server after changing it.

```toml
typst_common = "../typst-common"   # replaces the built-in typst-common; relative to this file
typst = "typst"                     # typst binary
grade_delay = "24h"                 # deadline -> return (units: m, h, d; e.g. "1d12h")
grade_jitter = "12h"                # + uniform random [0, jitter]

[grader]
provider = "anthropic"              # "anthropic", "openai" (any OpenAI-compatible API) or "fake"
model = "claude-opus-5-5"
base_url = ""                       # e.g. "http://localhost:11434/v1" for Ollama (openai provider)
api_key = "sk-..."
effort = "high"                     # optional; anthropic: low|medium|high|xhigh|max, openai: reasoning_effort
max_tokens_per_call = 16000         # optional; output limit per call, including thinking
max_calls_per_problem = 3           # optional; LLM calls per problem, over all retries
default_prompt = '''
You are a strict but fair grader for a proof-based university course.
'''                                 # optional; for courses without their own prompt
```

`max_calls_per_problem` and `max_tokens_per_call` cap what grading can cost: at most
`max_calls_per_problem * max_tokens_per_call` output tokens per answered problem, however often
grading is retried automatically or the server restarted. See [Grading and state](#grading-and-state)
for what happens at the cap.

`provider = "fake"` returns placeholder feedback without calling an LLM. Use it
to try the app.

## Grading and state

Submissions, grading state and results are in `lonemark.db` too. To regrade an assignment, stop the server, run
`lonemark regrade <course>/<assignment>` and start it again. This grades (and
pays for) every problem again.

Grading starts up to 10 minutes after the deadline, and a failed grading is retried
every 10 minutes. Each problem gets at most `max_calls_per_problem` LLM calls in total
(`problem_grading_state.llm_call_count`). Requests the provider rejects without
running the model, such as rate limits and outages, are free and don't count.
Every call is logged in `logs/llm.jsonl`, with its tokens, error and reply.

Grading a problem is given up when its calls run out, or at once if the reply
hits `max_tokens_per_call` or the model refuses, since a retry would fail the same way.
The site then shows "Grading needs attention", and the server log says why.
Problems already graded are kept. To resume, fix the cause (e.g. raise
`max_tokens_per_call`), stop the server, run
`lonemark retry-grading <course>/<assignment>` and start it again. Each problem
that was given up then gets up to `max_calls_per_problem` calls again.

Uploads are limited to a 200 KB `.typ`, since all of it is sent with every call.
