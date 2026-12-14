# Reviewing a comparison of two graders

You are given a report that `lonemark-bench run -baseline` wrote, such as
`benchmark/runs/<run>.typ`. It compares how two models graded the same homework
answers. Judge whether the new model's feedback is as good as the baseline's. The
report already compares the marks, so look at the reasons behind them.

## What to read

- The report has the main findings, then each problem with both models' feedback.
- `<run>.json`, next to the report, has the full statement and answer of each problem,
  its grading notes, and the feedback from every trial. The baseline has its own JSON
  file. The report shows only one trial for each different mark.

Go through the problems under "Look at these first". Skip any that only one model
graded.

## What to do for each problem

1. Read the statement, the grading notes and the whole answer. Work out for yourself
   what is wrong with the answer before you read the feedback. Neither model is known
   to be right, and neither are the accepted marks.
2. List the important issues that the baseline raised: wrong or missing steps, not
   typos or style. For each one, say whether it is real and whether the new model
   caught it. The same issue can be worded differently or attached to another quote.
3. Say whether each important issue that only the new model raised is real.
4. Say which mark is fairer, and why. If both are reasonable, say so.

If you can't tell whether a step is valid, say that instead of guessing.

## What to write

For each problem, write its label, both marks and a few sentences with the points
above. Quote the step of the answer that matters.

End with a short summary:

- how many real, important issues each model missed
- how many issues each model raised that aren't real
- any pattern, such as a kind of mistake that the new model overlooks
- any accepted marks that look wrong, with the range you suggest

Don't edit the assignment files or the report, and don't run the benchmark again: it
costs money. Your review doesn't replace the verdict at the top of the report. If you
disagree with it, say why.
