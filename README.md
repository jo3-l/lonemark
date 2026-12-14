# Lonemark

Lonemark is a self-hosted platform to manage self-assigned, proof-based problem sets with LLM autograding. (At the moment, only the Anthropic Messages and OpenAI-compatible chat completion APIs are supported, though any sufficiently intelligent model should do the job.) Its web interface mimicks the Crowdmark assignment platform, hence the name.

My motivation for building Lonemark was as follows. I strongly believe that struggling with and writing up clear solutions to problems is an essential step of the learning process that one [must not sidestep completely](https://jo3-l.dev/posts/llms-for-learning/#introduction). Unfortunately, at least personally, it's difficult to motivate myself to do this consistently when I'm self-studying a topic. A platform where I can assign myself problems to solve (or ask a LLM to do the same), hand in my solution writeups, and eventually receive a score back ought to help a little.

Of course, one could just prompt a LLM to check the solution directly. However, Lonemark presents the following (admittedly minor) advantages:

- It is possible to set deadlines and point values for problem sets; once the deadline passes, submissions are no longer accepted. (Of course one can modify the deadline in admin settings, but the point is there is a little friction to create some degree of realism.)
- LLM-generated feedback is rendered inline with the part of the solution that it quotes (if any), so that it's easier to see what the LLM is commenting on.
- There is an intentional delay between submitting the solution and receiving the LLM grading results. Moreover, a submission is not graded until the deadline passes. These design choices are intended to encourage checking the solution over yourself instead of just letting the LLM correct you.

## LLM usage statement

Most of the code in this project was written by Opus 5.5. We carefully reviewed and refactored nearly every line of code, with particular attention toward the LLM autograding loop. This README was written by hand without AI assistance.

## Installation and usage

To get Lonemark, ensure you have recent installations of Typst and Go and invoke `go install github.com/jo3-l/lonemark/cmd/lonemark`. Then run `lonemark`, which creates a SQLite database and configuration file in ~/.lonemark on first run and then spins up a local webserver.

_Managing courses and problem sets._ There is an admin interface accessible by appending `/admin` to the base webpage URL. If you'd like to use your LLM to help write and assign problems instead, follow the instructions under "Connect an agent" in the admin view to set up the Lonemark MCP server (`lonemark mcp`).

_Problem and solution format._ Problem statements must be written in Typst and may include figures. A corresponding Typst file with solution blocks to fill in will be automatically generated from the problem statements and can be downloaded from the assignment page. (At the moment, the solution template is tied to my Typst setup, so in particular [jo3-l/typst-common](https://github.com/jo3-l/typst-common) needs to be cloned alongside each solution file.) To submit, upload the filled-in Typst solution file.

_Grading_. Fill in your preferred LLM provider and credentials in `~/.lonemark/config.toml`. Once this is done, submissions will automatically be graded once the deadline passes, and released after a configurable delay (by default, one day plus some jitter).

## License

Lonemark is released into the public domain under the terms of the Unlicense.
