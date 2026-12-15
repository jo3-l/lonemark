# Lonemark

Lonemark is a self-hosted platform to manage self-assigned, proof-based problem sets with LLM autograding. (At the moment, only the Anthropic Messages and OpenAI-compatible chat completion APIs are supported, though any sufficiently intelligent model should do the job.) Its web interface mimicks the Crowdmark assignment platform, hence the name.

My motivation for building Lonemark was as follows. I strongly believe that struggling with and writing up clear solutions to problems is an essential step of the learning process that one [must not sidestep completely](https://jo3-l.dev/posts/llms-for-learning/#introduction). Unfortunately, at least personally, it's difficult to motivate myself to do this consistently when I'm self-studying a topic. A platform where I can assign myself problems to solve (or ask a LLM to do the same), hand in my solution writeups, and eventually receive a score back ought to help a little.

Of course, one could just prompt a LLM to check the solution directly. That said, Lonemark presents the following--admittedly minor--advantages:

- It is possible to set deadlines and point values for problem sets; once the deadline passes, submissions are no longer accepted. (Of course one can modify the deadline in admin settings, but the point is there is a little friction to create a degree of realism.)
- LLM-generated feedback is rendered inline with the part of the solution that it refers to when applicable.
- There is an intentional delay between submitting the solution and receiving the LLM grading results; morever, a submission is not graded until the deadline passes. These design choices are intended to encourage checking the solution over yourself instead of just letting the LLM correct you.

## LLM usage statement

Most of the code in this project was written by Opus 5.5. However, we then carefully reviewed and refactored nearly every line of code, with particular attention toward the LLM autograding loop. This README was written by hand without AI assistance.

## Installation and usage

To get Lonemark, ensure you have recent installations of Typst and Go and invoke

```
go install github.com/jo3-l/lonemark/cmd/lonemark
```

Then run `lonemark`, which automatically sets up a SQLite database and configuration file in ~/.lonemark on first run and then spins up a local webserver.

**Managing courses and problem sets.** There is an admin interface accessible by appending `/admin` to the base webpage URL. If you'd like to use your LLM to help write and assign problems instead, follow the instructions under "Connect an agent" in the admin view to set up the Lonemark MCP server (`lonemark mcp`).

**Problem and solution format.** Problem statements must be written in Typst and may include figures. A corresponding Typst file with solution blocks to fill in will be automatically generated from the problem statements and can be downloaded from the assignment page. (At the moment, the solution template is tied to my Typst setup, so in particular [jo3-l/typst-common](https://github.com/jo3-l/typst-common) needs to be cloned alongside each solution file.) To submit, upload the filled-in Typst solution file.

**Grading.** Fill in your preferred LLM provider and credentials in `~/.lonemark/config.toml`. Once this is done, submissions will automatically be graded once the deadline passes, and the grades released after a configurable delay (by default, one day plus some jitter).

## LLM grading accuracy and cost

It's natural to question how reliable LLM autograding is (and, perhaps as a secondary question, how cost-effective it is). The answer, at least for my purposes, is **very accurate and very cheap**.

As a limited experiment, I constructed a private benchmark using 8 of my past assignment submissions in various pure mathematics and computer science courses at Waterloo, for a total of 57 different question/answer pairs. (For copyright reasons I have no intent of sharing this benchmark.) I then ran the LLM grader harness on each of my 57 solutions three times each using the `lonemark-bench` command. A summary of the results using Opus 5.5 medium is as follows:

- The LLM flagged all issues that my assignment grader did when I took the course, in addition to various minor typos and gaps.
- The LLM caught a subtle real gap in one of my proofs that the grader missed. (I don't blame them, because my proof was quite convoluted...)
- The LLM-assigned score for each problem was always no higher than the grader's score, and usually the same (100%) on good solutions and slightly lower on solutions with a mistake.
- The LLM-assigned score was perfectly self-consistent across 3 repeated runs for 48/57 problems. For the remaining 9 the score across runs differed by at most 0.5 (out of around 5 points per problem).
- The average LLM-assigned score was 92%, whereas my true average assignment grade was around 100%.
  - To be clear, the graders identified all but one of the real gaps that the LLM did, but just chose to penalize it less (thank you!). Thus the correct interpretation is that the LLM is more harsh, not that the humans missed anything.
- The average cost per problem was $0.03.

My conclusion from the above experiment is if you submit legitimate responses (i.e., no deliberate malicious prompt injection shenanigans---though I doubt that would change much!), then Opus 5.5 should yield perfectly aceptable feedback. That said, I stress again that my benchmark is rather limited, especially because there were not many major mistakes to find.

## License

Lonemark is released into the public domain under the terms of the Unlicense.
