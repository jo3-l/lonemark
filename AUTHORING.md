# Authoring courses and assignments

This is the reference for people and agents writing courses and assignments for
lonemark. They are stored in its database, `lonemark.db`. There are no commands to
add or edit them yet.

The database is in the home folder: `~/.lonemark/`, unless `$LONEMARK_HOME` or
`-home` says otherwise. `lonemark check` compiles every assignment in it.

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

## Courses

| Field | |
|---|---|
| ID | Required, and can't be changed later, e.g. `cs341` |
| Name | Required, e.g. "CS 341: Algorithms" |
| Code | Shown in the Typst header and on the site, e.g. "CS 341" |
| Grader prompt | Replaces `default_prompt` for this course |

Course and assignment IDs use lowercase letters, digits, `-` and `_` (e.g.
`cs341`, `a3`, `ps-2`). Assignments that aren't in a course belong to `adhoc`.

The grader (`[grader]`: provider, model, credentials) and the return delay
(`grade_delay`, `grade_jitter`) are set only in `lonemark.toml`; a course or
assignment can't change them.

## Assignments

| Field | |
|---|---|
| ID | Required, and can't be changed later, e.g. `a3` |
| Title | Required, e.g. "Assignment 3" |
| Short title | A short label for lists, e.g. "A3" |
| Due | Required, with a UTC offset, e.g. `2026-12-20T23:59:00-05:00`. Must be in the future when it's set |
| Number | An integer or text, shown in the Typst header |
| Code | Overrides the course's code. Ad-hoc assignments have no course, so they set it here |
| Grading notes | Added to the grader prompt for every problem, e.g. "Proofs of correctness must state a loop invariant explicitly." |
| Figures | Files the statements use |
| Problems | At least one, in order |

Each problem has:

| Field | |
|---|---|
| ID | Required. Letters, digits and `.` `-` `(` `)` only, e.g. `2(a)` |
| Points | Required. Positive, in half points |
| Statement | Required. Typst markup |
| Short statement | Shown on the site instead of the statement, e.g. "Sorting lower bound" |
| Grading notes | Added to the grader prompt for this problem, e.g. "Accept any correct adversary argument." |
| Bonus | See [Points](#points) |

### Statements

- Statements are **Typst markup**, the same as inside `#problem[id][ ... ]`.
- Math uses Typst syntax: `$sum_(i=1)^n a_i$`, `$integral_X f dif mu$`,
  `$cal(A)$`, `$floor(log_2 n)$`. In math, write a literal slash as `\/` if you
  don't want a fraction (`$n\/2$`).
- Functions from `typst-common/assignment-template.typ` (`lemma`, `proof`, ...) are
  available. `prelude.typ` macros are not imported in the template, so don't use them in statements.
- Figures: add the file to the assignment and use
  `#image("heap.svg", width: 40%)`. SVG and PNG both work.
- Keep `[` and `]` balanced. The statement is wrapped in `#problem[id][...]`.
- Each part of a multi-part problem is its own entry: `"2(a)"`, `"2(b)"`.
  Put any shared setup at the start of the first part. Use exactly this id form:
  lonemark uses it to recognize parts of one problem, and gives the grader the
  earlier parts' statements when grading a later one.

### Short statements

By default the site shows each problem's full statement. A short statement shows
something briefer there instead, such as the problem's title. It's Typst markup
too (`Sorting in $O(n)$ time`). Only the site uses it: the template and the grader
always get the full statement, so it can be changed at any time without breaking
uploads.

### Figures and the grader

The grader reads Typst source and can't see images, neither a statement's nor a
student's. Give each figure in a statement an `alt` that says what it shows:
`#image("heap.svg", width: 40%, alt: "A max-heap with root 9 and ...")`.

### Points

Keep points uniform, so that they don't hint at how hard a problem is: by
default 10 for a problem without parts and 5 for each part of one with parts.
Whole or half points only. The assignment total is the sum, not counting bonus problems.

A problem (or part) can be a bonus: points earned on it are added
to the score, but it isn't part of the total, so skipping it costs nothing and
a score can exceed 100%. The site and the template label it "bonus", so don't
repeat that in the statement. At least one problem must not be a bonus.

## Converting a PDF assignment (for agents)

1. Read the PDF. Make one problem per gradeable part, with the id
   matching the PDF's numbering (`1`, `2(a)`, `2(b)`, ...).
2. Transcribe each statement into Typst markup exactly, including all math.
   Don't paraphrase or add hints.
3. Extract figures to SVG (preferred) or PNG, and reference them with `#image`,
   with an `alt` for the grader.
4. Where the PDF has no points, use the defaults under Points. Say in your reply
   which values you chose.
5. Ask for (or use the given) due date. Use the course's local UTC offset.

## What students get

The downloaded template is generated from the assignment:

```typst
#import "typst-common/assignment-template.typ": *
#show: assignment.with(course: "CS 341", num: 3)

#problem[1][
  Show that every comparison sort needs $Omega(n log n)$ comparisons.
]

#solution[

]
```

An answer runs from the first `#solution[` after its `#problem[id]` to the next
problem. The `#problem[id]`s are how the answers are found, so **changing a
problem's id or `bonus`, or adding a problem, after students have downloaded the
template breaks their uploads.** They would need to re-download and copy their
answers over. Editing a statement doesn't break uploads.
See [Editing after submissions](#editing-after-submissions).
Students may add anything (imports, `#let`s, lemmas) before the first
problem, and anything after a `#solution[...]`. Anything they add between a
`#problem` and its `#solution` is ignored.

## Editing after submissions

Answers are extracted when they're uploaded, and stored by problem id. The site
shows them, and the grader grades them, with the current assignment:

- Fixing a typo in a statement is safe. Don't change what a problem asks: the
  answers already submitted would be graded against the new question.
- Don't change a problem's id or remove the problem. Its answers would no
  longer be shown or graded, and a problem with a new id counts as unanswered.
- Don't remove or rename a figure, as answers may use it.
- Don't change points or bonus once grading starts. Scores already given
  don't change, but are shown out of the new points. If you have to, regrade.
- The due date can't be changed once grading starts.
- The return time is fixed when grading starts. Regrading sets it again.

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
