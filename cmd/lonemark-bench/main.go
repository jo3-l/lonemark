// Command lonemark-bench tests how well different models and prompts grade homework.
// It grades a collection of past answers, and saves the marks and feedback.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jo3-l/lonemark/internal/graderbench"
	"github.com/jo3-l/lonemark/internal/llmgrader"
)

const usage = `usage:
  lonemark-bench run   -model name [options]              grade every assignment in the benchmark folder, and save the results
  lonemark-bench grade -model name [options] <file.toml>  grade one assignment, and print the feedback
  lonemark-bench draft <file.typ>                         write the .toml file for a past assignment; you fill in the points

options for both:
  -dir folder      the benchmark folder (default "benchmark")
  -trials n        how many times to grade each problem (default 1)
  -max-spend usd   stop before spending more than this many US dollars (default 5)
  -no-cache        always make a new LLM request instead of using a saved reply
options for run:
  -baseline run    compare with an earlier run, e.g. "opus-5.5-20261214-203015"
  -only regexp     grade only the matching problems, e.g. "pmath348-a8 3"
  -dry-run         show how many LLM calls are needed, without making them
options for grade:
  -problem id      grade only this problem, e.g. "3(b)"

The benchmark folder contains:
  models/<name>.toml        a model to test, with its prompt and prices
  assignments/<name>.toml   the problems of a past assignment
  assignments/<name>.typ    the answers that were handed in
  runs/<run>.json           the results of a run
  runs/<run>.typ            the same as a readable report
  replies.jsonl             every LLM reply; asking the same thing again is free without -no-cache

To keep the API key out of the model files, set $LONEMARK_BENCH_API_KEY instead.
`

const apiKeyVar = "LONEMARK_BENCH_API_KEY"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		exitWithUsage()
	}
	switch cmd, args := args[0], args[1:]; cmd {
	case "run":
		return runBenchmark(ctx, args)
	case "grade":
		return gradeAssignment(ctx, args)
	case "draft":
		if len(args) != 1 || strings.HasPrefix(args[0], "-") {
			exitWithUsage()
		}
		return draftAssignment(args[0])
	}
	exitWithUsage()
	return nil
}

func exitWithUsage() {
	fmt.Fprint(os.Stderr, usage)
	os.Exit(2)
}

func newFlagSet(cmd string) *flag.FlagSet {
	flags := flag.NewFlagSet(cmd, flag.ExitOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	return flags
}

// gradingOptions are the options that run and grade share.
type gradingOptions struct {
	dir, model string
	trials     int
	maxSpend   float64
	noCache    bool
}

func (o *gradingOptions) addFlags(flags *flag.FlagSet) {
	flags.StringVar(&o.dir, "dir", "benchmark", "")
	flags.StringVar(&o.model, "model", "", "")
	flags.IntVar(&o.trials, "trials", 1, "")
	flags.Float64Var(&o.maxSpend, "max-spend", 5, "")
	flags.BoolVar(&o.noCache, "no-cache", false, "")
}

func (o *gradingOptions) valid() bool {
	return o.model != "" && o.trials >= 1
}

// newGrader returns the chosen model and a grader for it.
func (o *gradingOptions) newGrader() (*graderbench.Model, *graderbench.Grader, error) {
	model, err := graderbench.LoadModel(filepath.Join(o.dir, "models", o.model+".toml"))
	if err != nil {
		return nil, nil, err
	}
	if key := os.Getenv(apiKeyVar); key != "" {
		model.Grader.APIKey = key
	}
	grader, err := graderbench.NewGrader(model, filepath.Join(o.dir, "replies.jsonl"), o.noCache, o.maxSpend, os.Stderr)
	return model, grader, err
}

func runBenchmark(ctx context.Context, args []string) error {
	flags := newFlagSet("run")
	var options gradingOptions
	options.addFlags(flags)
	baseline := flags.String("baseline", "", "")
	only := flags.String("only", "", "")
	dryRun := flags.Bool("dry-run", false, "")
	flags.Parse(args)
	if flags.NArg() != 0 || !options.valid() {
		exitWithUsage()
	}

	onlyRegexp, err := regexp.Compile(*only)
	if err != nil {
		return fmt.Errorf("-only: %w", err)
	}
	problems, err := graderbench.LoadCorpus(filepath.Join(options.dir, "assignments"))
	if err != nil {
		return err
	}
	problems = slices.DeleteFunc(problems, func(p *graderbench.Problem) bool { return !onlyRegexp.MatchString(p.Label) })
	if len(problems) == 0 {
		return errors.New("no problems to grade")
	}
	model, grader, err := options.newGrader()
	if err != nil {
		return err
	}
	if *dryRun {
		callCount, maxCost := grader.DryRun(problems, options.trials)
		fmt.Printf("%d problems, %d new LLM calls\n", len(problems), callCount)
		fmt.Printf("They would cost $%.2f if every reply were as long as allowed. The run stops before spending more than $%.2f.\n", maxCost, options.maxSpend)
		return nil
	}
	client, err := llmgrader.NewClient(model.Grader)
	if err != nil {
		return err
	}
	runsDir := filepath.Join(options.dir, "runs")
	var baseRun *graderbench.Run
	if *baseline != "" {
		baseRun, err = graderbench.LoadRun(runsDir, *baseline)
		if err != nil {
			return fmt.Errorf("-baseline: %w", err)
		}
	}
	tempDir, err := os.MkdirTemp("", "lonemark-bench-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tempDir)
	reportWriter, err := graderbench.NewReportWriter("typst", tempDir)
	if err != nil {
		return err
	}

	started := time.Now()
	results, err := grader.Grade(ctx, client, problems, options.trials)
	if err != nil {
		howToContinue := "run the same command to continue"
		if options.noCache {
			howToContinue = "to continue, run the same command without -no-cache"
		}
		return fmt.Errorf("%w (finished replies are saved; %s)", err, howToContinue)
	}
	run := graderbench.NewRun(model, started, results)
	if err := run.Save(runsDir); err != nil {
		return err
	}
	var comparison *graderbench.Comparison
	if baseRun != nil {
		comparison = graderbench.Compare(baseRun, run)
	}
	reportPath, err := reportWriter.Write(ctx, runsDir, run, comparison)
	if err != nil {
		return err
	}
	graderbench.WriteSummary(os.Stdout, run, comparison)
	fmt.Printf("Spent now: $%.2f\nFull feedback: %s\n", grader.SpentUSD(), reportPath)
	return nil
}

func gradeAssignment(ctx context.Context, args []string) error {
	flags := newFlagSet("grade")
	var options gradingOptions
	options.addFlags(flags)
	problemID := flags.String("problem", "", "")
	flags.Parse(args)
	if flags.NArg() != 1 || !options.valid() {
		exitWithUsage()
	}

	path := flags.Arg(0)
	problems, err := graderbench.LoadAssignment(path)
	if err != nil {
		return err
	}
	if *problemID != "" {
		problems = slices.DeleteFunc(problems, func(p *graderbench.Problem) bool { return p.ID() != *problemID })
	}
	if len(problems) == 0 {
		return fmt.Errorf("%s has no answers to grade (problem %q)", path, *problemID)
	}
	model, grader, err := options.newGrader()
	if err != nil {
		return err
	}
	client, err := llmgrader.NewClient(model.Grader)
	if err != nil {
		return err
	}
	results, err := grader.Grade(ctx, client, problems, options.trials)
	if err != nil {
		return err
	}
	graderbench.WriteFeedback(os.Stdout, results)
	return nil
}
