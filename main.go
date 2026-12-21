// Copyright (c) 2023-2026 D. Bohdan
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
// THE SOFTWARE.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/alecthomas/repr"
	"github.com/mitchellh/go-wordwrap"
	"golang.org/x/term"
)

const (
	envVarAttempt           = "RECUR_ATTEMPT"
	envVarAttemptSinceReset = "RECUR_ATTEMPT_SINCE_RESET"
	envVarMaxAttempts       = "RECUR_MAX_ATTEMPTS"
	exitCodeBadUsage        = 2
	exitCodeCommandNotFound = 127
	exitCodeError           = 255
	exitCodeTimeout         = 124
	version                 = "3.4.0"

	invSqrt5 = 0.4472135954999579

	reportSecondsFormat = "%0.3f"
	reportPadding       = 2

	verboseLevelAttemptResults   = 1
	verboseLevelConditionDetails = 2
	verboseLevelConfig           = 3
	verboseLevelConfigWithZeros  = 4
	verboseLevelMax              = 4
)

type attempt struct {
	CommandFound     bool
	Duration         time.Duration
	ExitCode         int
	MaxAttempts      int
	Number           int
	NumberSinceReset int
	TotalTime        time.Duration
}

type interval struct {
	Start time.Duration
	End   time.Duration
}

func parseInterval(s string) (interval, error) {
	var start, end time.Duration
	var err error

	parts := strings.Split(s, ",")
	//nolint:mnd
	switch len(parts) {
	case 2:
		start, err = time.ParseDuration(strings.TrimRight(parts[0], " "))
		if err != nil {
			return interval{}, fmt.Errorf("invalid start duration: %s", parts[0])
		}

		end, err = time.ParseDuration(strings.TrimLeft(parts[1], " "))
		if err != nil {
			return interval{}, fmt.Errorf("invalid end duration: %s", parts[1])
		}
	case 1:
		end, err = time.ParseDuration(parts[0])
		if err != nil {
			return interval{}, fmt.Errorf("invalid end duration: %s", parts[0])
		}

		start = 0
	default:
		return interval{}, fmt.Errorf("invalid interval format: %s", s)
	}

	if start < 0 || end < 0 || start > end {
		return interval{}, fmt.Errorf("invalid interval values: start=%s, end=%s", start.String(), end.String())
	}

	return interval{Start: start, End: end}, nil
}

type commandStatus int

const (
	statusFinished commandStatus = iota
	statusTimeout
	statusNotFound
	statusUnknownError
)

type commandResult struct {
	Status   commandStatus
	ExitCode int
}

type reportFormat int

const (
	reportFormatNone reportFormat = iota
	reportFormatJSON
	reportFormatText
)

func (r reportFormat) String() string {
	switch r {
	case reportFormatNone:
		return "none"

	case reportFormatJSON:
		return "json"

	case reportFormatText:
		return "text"

	default:
		return "unknown"
	}
}

type reportConfig struct {
	Format reportFormat
	Path   string
}

func parseReportConfig(s string) reportConfig {
	if s == "" {
		return reportConfig{Format: reportFormatNone, Path: ""}
	}

	if path, found := strings.CutPrefix(s, "json:"); found {
		return reportConfig{
			Format: reportFormatJSON,
			Path:   path,
		}
	}

	if path, found := strings.CutPrefix(s, "text:"); found {
		return reportConfig{
			Format: reportFormatText,
			Path:   path,
		}
	}

	// Infer the format from the file extension.
	format := reportFormatText
	if strings.HasSuffix(s, ".json") {
		format = reportFormatJSON
	}

	return reportConfig{
		Format: format,
		Path:   s,
	}
}

type retryConfig struct {
	Command       string
	Args          []string
	Backoff       time.Duration
	Condition     string
	ConditionFile string
	ConstantDelay time.Duration
	DateTime      bool
	Fibonacci     bool
	HoldStderr    bool
	HoldStdout    bool
	MaxAttempts   int
	MaxDelay      time.Duration
	RandomDelay   interval
	RandomSeed    uint64
	ReplayStdin   bool
	Report        reportConfig
	Reset         time.Duration
	Timeout       time.Duration
	Verbose       int
}

type recurStats struct {
	Attempts         int
	CommandFound     []bool
	ConditionResults []bool
	ExitCodes        []int
	Failures         int
	Successes        int
	TotalTime        time.Duration
	WaitTimes        []time.Duration
}

const (
	backoffDefault       = time.Duration(0)
	conditionDefault     = "code == 0"
	conditionFileDefault = ""
	delayDefault         = time.Duration(0)
	jitterDefault        = "0,0"
	maxDelayDefault      = time.Hour
	maxAttemptsDefault   = 10
	randomSeedDefault    = uint64(0)
	reportDefault        = ""
	resetDefault         = -time.Second
	timeoutDefault       = -time.Second
)

type logWriter struct {
	dateTime  bool
	startTime time.Time
}

//nolint:mnd
func (w *logWriter) Write(bytes []byte) (int, error) {
	if w.dateTime {
		now := time.Now()

		//nolint:wrapcheck
		return fmt.Fprintf(
			os.Stderr,
			"recur [%s]: %s",
			strings.Replace(now.Format(time.RFC3339), "T", " ", 1),
			string(bytes),
		)
	}

	elapsed := time.Since(w.startTime)

	hours := int(elapsed.Hours())
	minutes := int(elapsed.Minutes()) % 60
	seconds := int(elapsed.Seconds()) % 60
	deciseconds := elapsed.Milliseconds() % 1000 / 100

	//nolint:wrapcheck
	return fmt.Fprintf(os.Stderr, "recur [%02d:%02d:%02d.%01d]: %s", hours, minutes, seconds, deciseconds, string(bytes))
}

type exitRequestError struct {
	Code int
}

func (e *exitRequestError) Error() string {
	return fmt.Sprintf("exit requested with code %d", e.Code)
}

func executeCommand(command string, args []string, timeout time.Duration, envVars []string, stdinContent []byte, holdStdout bool, holdStderr bool) (commandResult, []byte, []byte) {
	ctx := context.Background()

	if timeout >= 0 {
		var cancel context.CancelFunc

		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	cmd := exec.CommandContext(ctx, command, args...)
	var stdoutBuffer, stderrBuffer bytes.Buffer

	if holdStdout {
		cmd.Stdout = &stdoutBuffer
	} else {
		cmd.Stdout = os.Stdout
	}

	if holdStderr {
		cmd.Stderr = &stderrBuffer
	} else {
		cmd.Stderr = os.Stderr
	}

	if stdinContent == nil {
		cmd.Stdin = os.Stdin
	} else {
		cmd.Stdin = bytes.NewReader(stdinContent)
	}

	cmd.Env = append(os.Environ(), envVars...)

	err := cmd.Run()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return commandResult{
				Status:   statusTimeout,
				ExitCode: exitCodeTimeout,
			}, stdoutBuffer.Bytes(), stderrBuffer.Bytes()
		}

		var execErr *exec.Error
		if errors.As(err, &execErr) {
			return commandResult{
				Status:   statusNotFound,
				ExitCode: exitCodeCommandNotFound,
			}, nil, nil
		}

		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return commandResult{
				Status:   statusFinished,
				ExitCode: exitErr.ExitCode(),
			}, stdoutBuffer.Bytes(), stderrBuffer.Bytes()
		}

		return commandResult{
			Status:   statusUnknownError,
			ExitCode: exitCodeError,
		}, stdoutBuffer.Bytes(), stderrBuffer.Bytes()
	}

	return commandResult{
		Status:   statusFinished,
		ExitCode: cmd.ProcessState.ExitCode(),
	}, stdoutBuffer.Bytes(), stderrBuffer.Bytes()
}

func fib(n int) float64 {
	nf := float64(n)

	return math.Round((math.Pow(math.Phi, nf) - math.Pow(-math.Phi, -nf)) * invSqrt5)
}

func delayBeforeAttempt(attemptNum int, config retryConfig, rng *rand.Rand) time.Duration {
	if attemptNum == 1 {
		return 0
	}

	currFixed := config.ConstantDelay.Seconds()
	currFixed += math.Pow(config.Backoff.Seconds(), float64(attemptNum-1))

	if config.Fibonacci {
		currFixed += fib(attemptNum - 1)
	}

	if currFixed > config.MaxDelay.Seconds() {
		currFixed = config.MaxDelay.Seconds()
	}

	currRandom := config.RandomDelay.Start.Seconds() +
		rng.Float64()*(config.RandomDelay.End-config.RandomDelay.Start).Seconds()

	return time.Duration((currFixed + currRandom) * float64(time.Second))
}

func formatDuration(d time.Duration) string {
	d = d.Round(time.Millisecond)
	if d > time.Second {
		//nolint:mnd
		d = d.Round(100 * time.Millisecond)
	}

	zeroUnits := regexp.MustCompile("(^|[^0-9])(?:0h)?(?:0m)?(?:0s)?$")
	s := zeroUnits.ReplaceAllString(d.String(), "$1")

	if s == "" {
		return "0"
	}

	return s
}

func retry(config retryConfig, stdinContent []byte, rng *rand.Rand) (int, recurStats, error) {
	var stats recurStats
	var cmdResult commandResult
	var stdoutContent, stderrContent []byte
	var startTime time.Time
	var totalTime time.Duration

	stats.CommandFound = make([]bool, 0)
	stats.ConditionResults = make([]bool, 0)
	stats.ExitCodes = make([]int, 0)
	stats.WaitTimes = make([]time.Duration, 0)

	resetAttemptNum := 1
	for attemptNum := 1; config.MaxAttempts < 0 || attemptNum <= config.MaxAttempts; attemptNum++ {
		attemptSinceReset := attemptNum - resetAttemptNum + 1
		delay := delayBeforeAttempt(attemptSinceReset, config, rng)

		stats.WaitTimes = append(stats.WaitTimes, delay)

		if delay > 0 {
			if config.Verbose >= verboseLevelAttemptResults {
				log.Printf("waiting %s after attempt %d", formatDuration(delay), attemptNum-1)
			}

			time.Sleep(delay)
		}

		attemptStart := time.Now()
		if startTime.IsZero() {
			startTime = attemptStart
		}

		envVars := []string{
			fmt.Sprintf("%s=%d", envVarAttempt, attemptNum),
			fmt.Sprintf("%s=%d", envVarAttemptSinceReset, attemptSinceReset),
			fmt.Sprintf("%s=%d", envVarMaxAttempts, config.MaxAttempts),
		}
		cmdResult, stdoutContent, stderrContent = executeCommand(config.Command, config.Args, config.Timeout, envVars, stdinContent, config.HoldStdout, config.HoldStderr)

		attemptEnd := time.Now()
		attemptDuration := attemptEnd.Sub(attemptStart)
		totalTime = attemptEnd.Sub(startTime)

		stats.ExitCodes = append(stats.ExitCodes, cmdResult.ExitCode)
		stats.CommandFound = append(stats.CommandFound, cmdResult.Status != statusNotFound)

		if config.Reset >= 0 && attemptDuration >= config.Reset {
			resetAttemptNum = attemptNum
		}

		if config.Verbose >= verboseLevelAttemptResults {
			switch cmdResult.Status {
			case statusFinished:
				log.Printf("command exited with code %d on attempt %d", cmdResult.ExitCode, attemptNum)
			case statusTimeout:
				log.Printf("command timed out after %s on attempt %d", formatDuration(attemptDuration), attemptNum)
			case statusNotFound:
				log.Printf("command was not found on attempt %d", attemptNum)
			case statusUnknownError:
				log.Printf("unknown error occurred on attempt %d", attemptNum)
			}
		}

		attemptInfo := attempt{
			CommandFound:     cmdResult.Status != statusNotFound,
			Duration:         attemptDuration,
			ExitCode:         cmdResult.ExitCode,
			MaxAttempts:      config.MaxAttempts,
			Number:           attemptNum,
			NumberSinceReset: attemptSinceReset,
			TotalTime:        totalTime,
		}

		evalResult, err := evaluateCondition(attemptInfo, config.Condition, config.ConditionFile, stdinContent, stdoutContent, stderrContent, config.ReplayStdin, config.HoldStdout, config.HoldStderr)

		if evalResult.FlushStdout {
			os.Stdout.Write(stdoutContent)
		}

		if evalResult.FlushStderr {
			os.Stderr.Write(stderrContent)
		}

		stats.Attempts = attemptNum

		if err != nil {
			var exitErr *exitRequestError
			if errors.As(err, &exitErr) {
				return exitErr.Code, stats, nil
			}

			return 1, stats, fmt.Errorf("condition evaluation failed: %w", err)
		}

		stats.ConditionResults = append(stats.ConditionResults, evalResult.Success)

		if evalResult.Success {
			stats.Successes++

			return cmdResult.ExitCode, stats, nil
		}

		stats.Failures++

		if config.Verbose >= verboseLevelConditionDetails {
			log.Printf("condition not met; continuing to next attempt")
		}
	}

	stats.TotalTime = totalTime

	return cmdResult.ExitCode, stats, fmt.Errorf("maximum %d attempts reached", config.MaxAttempts)
}

func wrapForTerm(s string) string {
	width, _, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil {
		return s
	}

	return wordwrap.WrapString(s, uint(width))
}

func usage(w io.Writer, listOptions bool) {
	options := "[options]"
	if listOptions {
		options = "[-h] [-V] [-a <attempts>] [-b <backoff>] [-C <path>] [-c <condition>] [-d <delay>] [-E] [-F] [-I] [-j <jitter>] [-m <max-delay>] [-O] [-R <path>] [-r <reset-time>] [-s <seed>] [-T] [-t <timeout>] [-u] [-v]"
	}

	s := fmt.Sprintf(
		`Usage: %s %s [--] <command> [<arg> ...]`,
		filepath.Base(os.Args[0]),
		options,
	)

	fmt.Fprintln(w, wrapForTerm(s))
}

func singleQuote(s string) string {
	if s == "" {
		return "''"
	}

	valid := regexp.MustCompile("^[A-Za-z0-9_-]+$")

	if valid.MatchString(s) {
		return s
	}

	return "'" + s + "'"
}

func help() {
	usage(os.Stdout, false)

	s := fmt.Sprintf(
		`
Run a command repeatedly until it succeeds, with optional exponential backoff and jitter.

Arguments:
  <command>
          Command to run

  [<arg> ...]
          Arguments to the command

Options:
  -h, --help
          Print this help message and exit

  -V, --version
          Print version number and exit

  -a, --attempts <n>
          Maximum number of attempts (default: %v, negative for unlimited)

  -b, --backoff <duration>
          Exponential backoff; wait backoff^(n-1) seconds before attempt n (default: %v, disabled)

  -C, --condition-file <path>
          Success condition Starlark source file (default: disabled)

  -c, --condition <expr>
          Success condition (Starlark expression, default: %v)

  -d, --delay <duration>
          Constant delay (default: %v)

  -E, --hold-stderr
          Buffer standard error for each attempt and only print it on success

  -F, --fib
          Add fib(n-1) seconds of Fibonacci backoff before attempt n

  -I, --replay-stdin
          Read standard input until EOF at the start and replay it on each attempt

  -j, --jitter <max>|<min>,<max>
          Additional random delay (durations, default: %v, disabled)

  -m, --max-delay <duration>
          Maximum allowed sum of constant delay, exponential backoff, and Fibonacci backoff (default: %v, automatically increased to the constant delay if shorter)

  -O, --hold-stdout
          Buffer standard output for each attempt and only print it on success

  -R, --report <path>
          Report output (file path or '-' for stderr, prefix with 'json:' or 'text:' to override the format, default: disabled)

  -r, --reset <duration>
          Minimum attempt time that resets exponential and Fibonacci backoff (default: no reset)

  -s, --seed <n>
          Random seed for jitter (default: %v, automatic)

  -T, --date-time
          Print date-time per RFC 3339 instead of elapsed time in verbose mode

  -t, --timeout <duration>
          Timeout for each attempt (default: no timeout)

  -u, --unlimited
          Unlimited attempts (deprecated aliases: -f, --forever)

  -v, --verbose
          Increase verbosity (up to %v times: 1 attempt results, 2 condition details, 3-4 configuration)

Durations use Go syntax: 500ms, 2.5s, 1m, 1h.
Short options can be grouped (-uv = -u -v); an option that takes a value must come last (-uvd 1s).
Exit codes: the last command's exit code; 124 on timeout, 127 when the command is not found, 255 on internal error.
Docs: https://github.com/dbohdan/recur
`,
		maxAttemptsDefault,
		formatDuration(backoffDefault),
		singleQuote(conditionDefault),
		formatDuration(delayDefault),
		singleQuote(jitterDefault),
		formatDuration(maxDelayDefault),
		randomSeedDefault,
		verboseLevelMax,
	)

	fmt.Print(wrapForTerm(s))
}

// shortFlagHelp and shortFlagVersion are the single-letter options that short-circuit CLI argument parsing.
const shortFlagHelp = 'h'
const shortFlagVersion = 'V'

// shortOptionTakesValue reports whether the short option letter takes a value and whether it exists at all.
func shortOptionTakesValue(letter rune) (bool, bool) {
	switch letter {
	case 'a', 'b', 'c', 'C', 'd', 'j', 'm', 'R', 'r', 's', 't':
		return true, true

	case 'E', 'f', 'F', 'h', 'I', 'O', 'T', 'u', 'V', 'v':
		return false, true
	}

	return false, false
}

// longOptionTakesValue reports whether the long option takes a value and whether it exists at all.
func longOptionTakesValue(arg string) (bool, bool) {
	switch arg {
	case "--attempts", "--backoff", "--condition", "--condition-file", "--delay",
		"--jitter", "--max-delay", "--report", "--reset", "--seed", "--timeout":
		return true, true

	case "--date-time", "--fib", "--forever", "--help", "--hold-stderr", "--hold-stdout",
		"--replay-stdin", "--unlimited", "--verbose", "--version":
		return false, true
	}

	return false, false
}

// isOptionEnd reports whether arg ends recur's options.
func isOptionEnd(arg string) bool {
	return arg == "--" || !strings.HasPrefix(arg, "-")
}

// optionKind classifies recur's arguments as a type of option.
type optionKind int

const (
	// optionNone is an argument that is not a recur option: a value, "--", the command, or a bare "-".
	optionNone optionKind = iota
	// optionLong is a long option ("--delay").
	optionLong
	// optionShort is a short option or a group of them ("-u", "-uv").
	optionShort
)

// optionProblem indicates what is wrong with a short option or group, if anything.
type optionProblem int

const (
	// optionOK means every letter is a known option and only the last takes a value.
	optionOK optionProblem = iota
	// optionUnknownLetter means a letter is not a recur option.
	optionUnknownLetter
	// optionValueNotLast means a letter that takes a value isn't the last one.
	optionValueNotLast
)

// option is the result of classifying one argument to recur.
type option struct {
	kind optionKind
	// letters are the letters of a short option or group.
	letters []rune
	// takesValue reports whether the next argument is this option's value.
	takesValue bool
	// problem and problemLetter describe the first bad letter of a short option or group.
	// A group with a problem takes no value.
	problem       optionProblem
	problemLetter rune
}

// newOption returns an option of the given kind with every other field at its zero value: no problem, doesn't take a value.
func newOption(kind optionKind, letters []rune) option {
	return option{
		kind:          kind,
		letters:       letters,
		takesValue:    false,
		problem:       optionOK,
		problemLetter: 0,
	}
}

// classifyOption inspects arg as one argument to recur (before arguments that are passed through).
//
// A short option or group is valid when every letter is a known option and only the last letter takes a value.
// A long option is valid when it is a known option.
// Anything else is optionNone, which callers treat as "not recur's business" (a value, "--", the command, or a bare "-").
func classifyOption(arg string) option {
	if isOptionEnd(arg) {
		return newOption(optionNone, nil)
	}

	if takesValue, known := longOptionTakesValue(arg); known {
		opt := newOption(optionLong, nil)
		opt.takesValue = takesValue

		return opt
	}

	letters, hasDash := strings.CutPrefix(arg, "-")
	if !hasDash || strings.HasPrefix(letters, "-") || letters == "" {
		return newOption(optionNone, nil)
	}

	opt := newOption(optionShort, []rune(letters))

	if len(opt.letters) == 1 {
		// A single short option, known or not, is handled by the main option loop rather than here.
		// Only groups are validated in the preprocessing pass.
		opt.takesValue, _ = shortOptionTakesValue(opt.letters[0])

		return opt
	}

	last := len(opt.letters) - 1

	for idx, letter := range opt.letters {
		takesValue, known := shortOptionTakesValue(letter)
		if !known {
			opt.problem = optionUnknownLetter
			opt.problemLetter = letter

			return opt
		}

		if takesValue && idx != last {
			opt.problem = optionValueNotLast
			opt.problemLetter = letter

			return opt
		}
	}

	opt.takesValue, _ = shortOptionTakesValue(opt.letters[last])

	return opt
}

// expandOptionGroups rewrites groups of short options into one argument per option ("-uvd 1s" to "-u -v -d 1s").
//
// Boolean options can be grouped freely.
// An option that takes a value is only allowed as the last option in a group and takes the next argument as its value.
// Gluing a value to its option ("-a5", "-uvd1s") is rejected because it makes the boundary between the options and value ambiguous.
//
// Everything starting with from "--" or the first non-option argument is copied verbatim.
func expandOptionGroups(args []string) ([]string, error) {
	out := make([]string, 0, len(args))

	for i := 0; i < len(args); i++ {
		arg := args[i]

		if isOptionEnd(arg) {
			return append(out, args[i:]...), nil
		}

		opt := classifyOption(arg)

		switch opt.problem {
		case optionUnknownLetter:
			return nil, fmt.Errorf("unknown option: -%c in %s", opt.problemLetter, arg)

		case optionValueNotLast:
			return nil, fmt.Errorf(
				"invalid option: -%c in %s takes a value; make -%[1]c the last in its group or split it out", opt.problemLetter, arg,
			)

		case optionOK:
		}

		if opt.kind != optionShort {
			out = append(out, arg)
		} else {
			for _, letter := range opt.letters {
				out = append(out, "-"+string(letter))
			}
		}

		// Copy the value of an option that takes one.
		// The value may look like an option ("-d -1s"), but it is never "--":
		// that always ends recur's options and is left in place, so the option is reported as having no value.
		if opt.takesValue && i+1 < len(args) && args[i+1] != "--" {
			i++
			out = append(out, args[i])
		}
	}

	return out, nil
}

// findHelpOrVersion scans recur's options for the first request for help or version.
// Either short-circuits all other usage errors.
//
// The scan skips the values of options that take them, so "-c -h" is processed correctly.
// It is deliberately independent of whether the rest of the command line would parse: "-uXh" still prints help.
func findHelpOrVersion(args []string) (bool, bool) {
	for i := 0; i < len(args); i++ {
		arg := args[i]

		if isOptionEnd(arg) {
			return false, false
		}

		switch arg {
		case "--help":
			return true, false

		case "--version":
			return false, true
		}

		opt := classifyOption(arg)

		for _, letter := range opt.letters {
			switch letter {
			case shortFlagHelp:
				return true, false

			case shortFlagVersion:
				return false, true
			}
		}

		// Skip the value of an option that takes one with the exception of "--", which always ends the processing of options.
		// The scan then stops at "--" on the next iteration.
		// (For "-a -- cmd", "-a" has no value.)
		if opt.takesValue && i+1 < len(args) && args[i+1] != "--" {
			i++
		}
	}

	return false, false
}

func parseArgs() retryConfig {
	config := retryConfig{
		Args:          []string{},
		Backoff:       backoffDefault,
		Command:       "",
		Condition:     conditionDefault,
		ConditionFile: "",
		ConstantDelay: delayDefault,
		DateTime:      false,
		Fibonacci:     false,
		HoldStderr:    false,
		HoldStdout:    false,
		MaxAttempts:   maxAttemptsDefault,
		MaxDelay:      maxDelayDefault,
		RandomDelay:   interval{Start: 0, End: 0},
		RandomSeed:    randomSeedDefault,
		ReplayStdin:   false,
		Reset:         resetDefault,
		Timeout:       timeoutDefault,
		Verbose:       0,
		Report:        reportConfig{Format: reportFormatNone, Path: ""},
	}

	usageError := func(message string, badValue any) {
		usage(os.Stderr, true)

		fmt.Fprintf(os.Stderr, "\nError: "+message+"\n", badValue)
		os.Exit(exitCodeBadUsage)
	}

	// Help and version take precedence over other usage errors.
	if printHelp, printVersion := findHelpOrVersion(os.Args[1:]); printHelp || printVersion {
		if printHelp {
			help()
		} else {
			fmt.Printf("%s\n", version)
		}

		os.Exit(0)
	}

	// Expand groups of short options ("-uv" to "-u -v").
	expanded, err := expandOptionGroups(os.Args[1:])
	if err != nil {
		usageError("%v", err)
	}

	args := append([]string{os.Args[0]}, expanded...)

	// Parse the command-line options.
	var i int
	conditionSet := false
	conditionFileSet := false

	nextArg := func(flag string) string {
		i++

		if i >= len(args) || args[i] == "--" {
			usageError("no value for option: %s", flag)
		}

		return args[i]
	}

	for i = 1; i < len(args); i++ {
		arg := args[i]

		if arg == "--" {
			i++

			break
		}

		if !strings.HasPrefix(arg, "-") {
			break
		}

		switch arg {
		case "-a", "--attempts":
			value := nextArg(arg)

			maxAttempts, err := strconv.Atoi(value)
			if err != nil {
				usageError("invalid maximum number of attempts: %v", value)
			}

			config.MaxAttempts = maxAttempts

		case "-b", "--backoff":
			value := nextArg(arg)

			backoff, err := time.ParseDuration(value)
			if err != nil {
				usageError("invalid backoff: %v", value)
			}

			config.Backoff = backoff

		case "-c", "--condition":
			config.Condition = nextArg(arg)
			config.ConditionFile = ""
			conditionSet = true

		case "-C", "--condition-file":
			config.Condition = ""
			config.ConditionFile = nextArg(arg)
			conditionFileSet = true

		case "-d", "--delay":
			value := nextArg(arg)

			delay, err := time.ParseDuration(value)
			if err != nil {
				usageError("invalid delay: %v", value)
			}

			config.ConstantDelay = delay
			if config.MaxDelay < config.ConstantDelay {
				config.MaxDelay = config.ConstantDelay
			}

		case "-E", "--hold-stderr":
			config.HoldStderr = true

		case "-F", "--fib":
			config.Fibonacci = true

		case "-I", "--replay-stdin":
			config.ReplayStdin = true

		case "-j", "--jitter":
			jitter, err := parseInterval(nextArg(arg))
			if err != nil {
				usageError("invalid jitter: %v", err)
			}

			config.RandomDelay = jitter

		case "-m", "--max-delay":
			value := nextArg(arg)

			maxDelay, err := time.ParseDuration(value)
			if err != nil {
				usageError("invalid maximum delay: %v", value)
			}

			config.MaxDelay = maxDelay

		case "-O", "--hold-stdout":
			config.HoldStdout = true

		case "-R", "--report":
			reportStr := nextArg(arg)
			report := parseReportConfig(reportStr)

			config.Report = report

		case "-r", "--reset":
			value := nextArg(arg)

			reset, err := time.ParseDuration(value)
			if err != nil {
				usageError("invalid reset time: %v", value)
			}

			config.Reset = reset

		case "-s", "--seed":
			value := nextArg(arg)

			seed, err := strconv.ParseUint(value, 10, 64)
			if err != nil {
				usageError("invalid random seed: %v", value)
			}

			config.RandomSeed = seed

		case "-T", "--date-time":
			config.DateTime = true

		case "-t", "--timeout":
			value := nextArg(arg)

			timeout, err := time.ParseDuration(value)
			if err != nil {
				usageError("invalid timeout: %v", value)
			}

			config.Timeout = timeout

		case "-u", "--unlimited", "-f", "--forever":
			config.MaxAttempts = -1

		case "-v", "--verbose":
			config.Verbose++

		default:
			usageError("unknown option: %v", arg)
		}
	}

	if conditionSet && conditionFileSet {
		usageError("-C/--condition-file and -c/--condition are mutually exclusive%v", "")
	}

	// Reject empty expressions early, before the command runs.
	if conditionSet && strings.TrimSpace(config.Condition) == "" {
		usageError("--condition must not be empty%v", "")
	}

	// Reject syntactically invalid expressions early too.
	// The parser's error  message is the same evaluation would give, just before the command runs instead of after the first attempt.
	// Starlark is dynamically typed.
	// Name and type errors are not caught here.
	if conditionSet {
		if err := checkCondition(config.Condition); err != nil {
			usageError("invalid condition: %v", err)
		}
	}

	if config.Verbose > verboseLevelMax {
		usageError("up to %d verbose options is allowed", verboseLevelMax)
	}

	if i >= len(args) {
		usageError("<command> is required%v", "")
	}

	if args[i] == "" {
		usageError("<command> must not be empty%v", "")
	}

	config.Command = args[i]
	config.Args = args[i+1:]

	return config
}

func formatList[T any](list []T) string {
	strs := make([]string, len(list))

	for i, elem := range list {
		rv := reflect.ValueOf(elem)

		switch rv.Kind() {
		case reflect.Float64, reflect.Float32:
			strs[i] = fmt.Sprintf(reportSecondsFormat, rv.Float())

		default:
			strs[i] = fmt.Sprintf("%v", elem)
		}
	}

	return strings.Join(strs, ", ")
}

func generateReport(stats recurStats, report reportConfig) {
	if report.Format == reportFormatNone {
		return
	}

	type reportData struct {
		Attempts     int       `json:"attempts"`
		CommandFound []bool    `json:"command_found"`
		ConditionMet []bool    `json:"condition_met"`
		ExitCodes    []int     `json:"exit_codes"`
		Failures     int       `json:"failures"`
		Successes    int       `json:"successes"`
		TotalTime    float64   `json:"total_time"`
		WaitTimes    []float64 `json:"wait_times"`
	}

	waitTimeSeconds := make([]float64, len(stats.WaitTimes))
	for i, wt := range stats.WaitTimes {
		waitTimeSeconds[i] = wt.Seconds()
	}

	data := reportData{
		Attempts:     stats.Attempts,
		CommandFound: stats.CommandFound,
		ConditionMet: stats.ConditionResults,
		ExitCodes:    stats.ExitCodes,
		Failures:     stats.Failures,
		Successes:    stats.Successes,
		TotalTime:    stats.TotalTime.Seconds(),
		WaitTimes:    waitTimeSeconds,
	}

	var output io.Writer
	if report.Path == "-" {
		output = os.Stderr
	} else {
		file, err := os.Create(report.Path)
		if err != nil {
			log.Printf("failed to create report file: %v", err)

			return
		}
		defer file.Close()

		output = file
	}

	switch report.Format {
	case reportFormatJSON:
		var jsonData []byte
		var err error

		if report.Path == "-" {
			jsonData, err = json.Marshal(data)
		} else {
			jsonData, err = json.MarshalIndent(data, "", "    ")
		}

		if err != nil {
			log.Printf("failed to marshal report to JSON: %v", err)

			return
		}

		fmt.Fprintf(output, "%s\n", string(jsonData))

	case reportFormatText:
		tw := tabwriter.NewWriter(output, 0, 0, reportPadding, ' ', tabwriter.AlignRight)

		fmt.Fprintln(output)
		fmt.Fprintf(tw, "Total attempts: \t%d\n", data.Attempts)
		fmt.Fprintf(tw, "Successes: \t%d\n", data.Successes)
		fmt.Fprintf(tw, "Failures: \t%d\n", data.Failures)

		fmt.Fprintf(tw, "\t\n")
		fmt.Fprintf(tw, "Total time: \t"+reportSecondsFormat+"\n", data.TotalTime)
		fmt.Fprintf(tw, "Wait times: \t%s\n", formatList(data.WaitTimes))

		fmt.Fprintf(tw, "\t\n")
		fmt.Fprintf(tw, "Condition met: \t%s\n", formatList(data.ConditionMet))
		fmt.Fprintf(tw, "Command found: \t%s\n", formatList(data.CommandFound))
		fmt.Fprintf(tw, "Exit codes: \t%s\n", formatList(data.ExitCodes))

		tw.Flush()

	default:
		panic("unreachable")
	}
}

func main() {
	config := parseArgs()

	// Initialize the random number generator for jitter.
	var pcg *rand.PCG
	if config.RandomSeed == randomSeedDefault {
		//nolint:gosec
		pcg = rand.NewPCG(rand.Uint64(), rand.Uint64())
	} else {
		pcg = rand.NewPCG(config.RandomSeed, 0)
	}

	// Configure logging.
	customWriter := &logWriter{
		dateTime:  config.DateTime,
		startTime: time.Now(),
	}
	log.SetOutput(customWriter)
	log.SetFlags(0)

	var stdinContent []byte
	if config.ReplayStdin {
		stdinContent = []byte{}

		stat, err := os.Stdin.Stat()
		if err != nil {
			log.Printf("failed to stat stdin: %v", err)
			os.Exit(1)
		}

		if stat.Mode()&os.ModeCharDevice == 0 {
			stdinContent, err = io.ReadAll(os.Stdin)
			if err != nil {
				log.Printf("failed to read stdin: %v", err)
				os.Exit(1)
			}
		}
	}

	if config.Verbose >= verboseLevelConfig {
		opts := []repr.Option{
			repr.Indent("\t"),
			repr.OmitEmpty(false),
		}

		if config.Verbose >= verboseLevelConfigWithZeros {
			opts = append(opts, repr.OmitZero(false))
		}

		log.Printf("configuration:\n%s\n", repr.String(config, opts...))
	}

	//nolint:gosec
	exitCode, stats, err := retry(config, stdinContent, rand.New(pcg))
	if err != nil {
		log.Printf("%v", err)
	}

	generateReport(stats, config.Report)

	os.Exit(exitCode)
}
