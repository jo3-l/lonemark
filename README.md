# Lonemark

Lonemark is a self-hosted platform to manage self-assigned, proof-based problem sets with LLM autograding. (At the moment, only the Anthropic Messages and OpenAI-compatible chat completion APIs are supported, though any sufficiently intelligent model should do the job.) Its web interface mimicks the Crowdmark grading platform, hence the name.

My motivation for building Lonemark was as follows. I strongly believe that struggling with and writing up clear solutions to problems is an essential step of the learning process that one [must not sidestep completely](https://jo3-l.dev/posts/llms-for-learning/#introduction). Unfortunately, at least personally, it's difficult to motivate myself to do this consistently when I'm self-studying a topic. A platform where I can assign myself problems to solve (or ask a LLM to do the same), hand in my solution writeups, and eventually receive a score back ought to help a little.

Of course, one could just prompt a LLM to check the solution directly. That said, Lonemark presents the following--admittedly minor--advantages:

- It is possible to set deadlines and point values for assignments, just like a real grading platform. (Of course one can modify the deadline in admin settings, but the point is there is a little friction to create a degree of realism.)
- LLM-generated feedback is rendered inline with the part of the solution that it refers to when applicable.
- There is an artificial delay between submitting the solution and receiving the LLM grading results. Morever, solutions are not graded until after the deadline passes. These design choices are intended to encourage checking the solution over yourself instead of just letting the LLM correct you.

## LLM usage statement

Most of the code in this project was initially written by Opus 5.5. However, we then carefully reviewed and refactored nearly every line of code, with particular attention toward the LLM grading harness. This README was written by hand without AI assistance.

## Installation and usage

To get Lonemark, ensure you have recent installations of Typst and Go and invoke

```
go install github.com/jo3-l/lonemark/cmd/lonemark
```

Then run `lonemark`, which automatically sets up a SQLite database and configuration file in ~/.lonemark on first run and then spins up a local webserver.

**Managing courses and assignments.** There is an admin interface accessible by appending `/admin` to the base webpage URL. If you'd like to use your LLM to help write and assign problems instead, follow the instructions under "Connect an agent" in the admin view to set up the Lonemark MCP server (`lonemark mcp`).

**Problem and solution format.** Problem statements must be written in Typst and may include figures. A corresponding Typst file with solution blocks to fill in will be automatically generated from the problem statements and can be downloaded from the assignment page. (At the moment, the solution template is coupled to my Typst setup, so in particular [jo3-l/typst-common](https://github.com/jo3-l/typst-common) needs to be cloned alongside each solution file.) To submit, upload the filled-in Typst solution file.

**Grading.** Fill in your preferred LLM provider and credentials in `~/.lonemark/lonemark.toml`. Once this is done, submissions will automatically be graded once the deadline passes, and the grades released after a configurable delay (by default, one day plus some jitter). You can optionally configure desktop and push notifications using [ntfy](https://ntfy.sh/) to inform you when grades are released.

It's possible to resubmit once to fix mistakes after grades are released, with a cap on the number of points you can gain.

## LLM grading accuracy and cost

It's natural to question how reliable LLM autograding is (and, perhaps as a secondary question, how cost-effective it is). The answer, at least for my purposes, is **very accurate and very cheap**.

As a limited experiment, I constructed a private benchmark using 8 of my past assignment submissions in various pure mathematics and computer science courses at Waterloo, for a total of 57 different question/answer pairs. (For copyright reasons I have no intent of sharing this benchmark.) I then ran the LLM grader harness on each of my 57 solutions three times each using the `lonemark-bench` command. A summary of the results with Opus 5.5 medium as the grader model follows.

- The LLM flagged all issues that the respective course TA did for all solutions, in addition to various minor typos and gaps.
- The LLM flagged a subtle, major gap in one solution that the TA missed. (I don't blame them, because my proof was quite convoluted...)
- The LLM-assigned score for each problem was always no higher than the TA's, usually the same (100%) on good solutions and slightly lower on solutions with a mistake.
- The LLM-assigned score was perfectly self-consistent across 3 repeated runs for 48/57 problems. For the remaining 9 the score across runs differed by at most 0.5 (out of around 5 points per problem).
- The average LLM-assigned score was 92%, whereas my actual average assignment grade was essentially 100%.
  - To be clear, the TAs identified all but one of the real gaps that the LLM did, but just chose to penalize it less (thank you!). Thus the correct interpretation is that the LLM is more harsh, not that the humans missed anything.
- The average cost per problem was $0.03.

The conclusions one can draw from the above results are doubtless limited. A notable shortcoming of the benchmark is that my assignment solutions rarely take a completely incorrect approach. It is possible that the grader is too harsh (or too lenient) on this kind of error, but the benchmark would not detect this. Nonetheless, I believe the benchmark shows that LLM-based grading is a viable approach for proof-based problem sets for self-study, in that it reliably identifies errors in submissions, even though the point deductions might not be perfectly calibrated in all cases. (I do consider the point deductions on the benchmark fair, though undoubtedly erring on the strict side.)

## License

Lonemark is released into the public domain under the terms of the Unlicense.
